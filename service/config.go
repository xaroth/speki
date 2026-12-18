package service

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/xaroth/speki/auth/seal"
	"github.com/xaroth/speki/gh"
	"github.com/xaroth/speki/library"
	"github.com/xaroth/speki/library/index"
	"github.com/xaroth/speki/mcpserver"
	"github.com/xaroth/speki/telemetry"
)

// Config is everything speki needs to run. It knows nothing about files or environment variables;
// cmd/speki fills it in. Zero values mean "use the default".
type Config struct {
	// PublicURL is the address clients reach speki at. Tokens are bound to it, and every URL speki hands
	// out is built from it, never from request headers.
	PublicURL string `yaml:"public_url"`
	// Listen is the address of the public server: MCP, sign-in, health checks.
	Listen string `yaml:"listen"`
	// MetricsListen is the address of the internal server: metrics and the status page. It must differ
	// from Listen, so the internal endpoints are never reachable through the public port.
	MetricsListen string    `yaml:"metrics_listen"`
	GitHub        GitHub    `yaml:"github"`
	Access        Access    `yaml:"access"`
	Auth          Auth      `yaml:"auth"`
	Sync          Sync      `yaml:"sync"`
	Redis         Redis     `yaml:"redis"`
	Telemetry     Telemetry `yaml:"telemetry"`
	Instance      Instance  `yaml:"instance"`
	SQLite        SQLite    `yaml:"sqlite"`
	Skills        Skills    `yaml:"skills"`

	// Version is speki's version, shown to MCP clients. Not configuration: cmd/speki sets it.
	Version string `yaml:"-"`
}

// Access configures who gets in.
type Access struct {
	// RequiredOrgs: users must be an active member of at least one. Empty means no organisation check.
	RequiredOrgs []string `yaml:"required_orgs"`
}

// Auth configures sign-in.
type Auth struct {
	// Key is a single key speki seals its tokens with: base64 of at least 32 random bytes. It can't be
	// rotated; Keys can. Set one of Key and Keys.
	Key string `yaml:"key"`
	// Keys is the key file speki seals its tokens with.
	Keys string `yaml:"keys"`
	// ClientMetadataHosts are where client metadata documents are accepted from: each a host, optionally
	// followed by a path prefix. Default claude.ai/oauth/.
	ClientMetadataHosts []string `yaml:"client_metadata_hosts"`
	// SignInDays makes users sign in again this many days after signing in. Zero means no limit.
	SignInDays int64 `yaml:"sign_in_days"`
}

func (a Auth) keyring() (*seal.Keyring, error) {
	if a.Key != "" {
		k, err := seal.SingleKey(a.Key)
		if err != nil {
			return nil, fmt.Errorf("auth.key: %w", err)
		}
		return k, nil
	}
	k, err := seal.ParseKeyring([]byte(a.Keys))
	if err != nil {
		return nil, fmt.Errorf("auth.keys: %w", err)
	}
	return k, nil
}

// GitHub identifies the GitHub App and where to reach GitHub.
type GitHub struct {
	AppID        int64  `yaml:"app_id"`
	PrivateKey   string `yaml:"private_key"` // PEM
	ClientID     string `yaml:"client_id"`
	ClientSecret string `yaml:"client_secret"`
	// AllowedAccounts are the numeric IDs of the accounts whose installations count. Empty means the
	// account that owns the app.
	AllowedAccounts []int64 `yaml:"allowed_accounts"`
	// APIURL, GitURL and OAuthURL must be https, except on a loopback host. GitURL may also be a local
	// path.
	APIURL   string `yaml:"api_url"`   // default https://api.github.com/
	GitURL   string `yaml:"git_url"`   // default https://github.com
	OAuthURL string `yaml:"oauth_url"` // default https://github.com
}

// Sync configures the local copies of vaults.
type Sync struct {
	DataDir           string        `yaml:"data_dir"`
	PollInterval      time.Duration `yaml:"poll_interval"`
	DiscoveryInterval time.Duration `yaml:"discovery_interval"`
}

// SQLite sets the memory limits of the SQLite in speki, for the whole process, in MiB.
type SQLite struct {
	// MemoryLimit is where SQLite's allocations fail. Searches and index builds fail past it too.
	MemoryLimit int64 `yaml:"memory_limit_mib"`
	// QueryMemory is where agents' SQL queries are stopped, below MemoryLimit so searches and index
	// builds keep the rest.
	QueryMemory int64 `yaml:"query_memory_mib"`
}

// Redis is the shared store that lets several instances run side by side. Without it, speki runs as a
// single instance and keeps that state in memory.
type Redis struct {
	// URL is redis:// or rediss://, with any password in it.
	URL string `yaml:"url"`
}

// Instance says what this speki is, for people and agents using more than one. All optional.
type Instance struct {
	// Name is a short identifier, advertised as the implementation name.
	Name string `yaml:"name"`
	// Title is shown to people and agents, on one line.
	Title string `yaml:"title"`
	// Description says what belongs here, so agents search and write in the right place.
	Description string `yaml:"description"`
}

func (i Instance) identity() mcpserver.Identity {
	return mcpserver.Identity{
		Name:        i.Name,
		Title:       i.Title,
		Description: i.Description,
	}
}

// Skills names the vaults that may serve skills. Empty means skills are off.
type Skills struct {
	// Vaults are in order of precedence: when two serve a skill of the same name, the earlier one wins.
	Vaults []SkillVault `yaml:"vaults"`
}

// SkillVault is a vault that may serve skills.
type SkillVault struct {
	// Repo is the vault's repository, owner/repo, matched case-insensitively.
	Repo string `yaml:"repo"`
	// Frontmatter are the keys this vault's skills may use on top of the default ones.
	Frontmatter []string `yaml:"frontmatter"`
}

func (s Skills) library() []library.SkillVault {
	out := make([]library.SkillVault, 0, len(s.Vaults))
	for _, v := range s.Vaults {
		out = append(out, library.SkillVault{Repo: v.Repo, Frontmatter: v.Frontmatter})
	}
	return out
}

// GitHub's rules for account and repository names, loosened to accept any case.
var ownerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
var repoPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
var frontmatterKeyPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

func (s Skills) validate() []error {
	var errs []error
	repos := make(map[string]bool, len(s.Vaults))
	for _, v := range s.Vaults {
		owner, name, ok := strings.Cut(v.Repo, "/")
		if !ok || !ownerPattern.MatchString(owner) || !repoPattern.MatchString(name) || name == "." || name == ".." {
			errs = append(errs, fmt.Errorf("skills.vaults: %q isn't a GitHub repository, owner/repo", v.Repo))
			continue
		}
		repo := strings.ToLower(v.Repo)
		if repos[repo] {
			errs = append(errs, fmt.Errorf("skills.vaults: %s is listed twice", v.Repo))
		}
		repos[repo] = true
		keys := make(map[string]bool, len(v.Frontmatter))
		for _, k := range v.Frontmatter {
			switch {
			case !frontmatterKeyPattern.MatchString(k):
				errs = append(errs, fmt.Errorf("skills.vaults: %s: frontmatter key %q isn't lower-case letters, digits and dashes", v.Repo, k))
			case keys[k]:
				errs = append(errs, fmt.Errorf("skills.vaults: %s: frontmatter key %s is listed twice", v.Repo, k))
			}
			keys[k] = true
		}
	}
	return errs
}

// Telemetry configures logging and tracing.
type Telemetry struct {
	// LogLevel is debug, info, warn or error.
	LogLevel string `yaml:"log_level"`
	// Tracing sends OpenTelemetry traces where the standard OTEL_EXPORTER_OTLP_* variables say.
	Tracing bool `yaml:"tracing"`
}

func (c Config) withDefaults() Config {
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.MetricsListen == "" {
		c.MetricsListen = ":9090"
	}
	if c.GitHub.GitURL == "" {
		c.GitHub.GitURL = "https://github.com"
	}
	c.GitHub.GitURL = strings.TrimSuffix(c.GitHub.GitURL, "/")
	c.PublicURL = strings.TrimSuffix(c.PublicURL, "/")
	if c.GitHub.OAuthURL == "" {
		c.GitHub.OAuthURL = gh.DefaultOAuthURL
	}
	if len(c.Auth.ClientMetadataHosts) == 0 {
		c.Auth.ClientMetadataHosts = []string{"claude.ai/oauth/"}
	}
	if c.Version == "" {
		c.Version = "dev"
	}
	if c.Sync.DataDir == "" {
		c.Sync.DataDir = "data"
	}
	if c.Sync.PollInterval == 0 {
		c.Sync.PollInterval = time.Minute
	}
	if c.Sync.DiscoveryInterval == 0 {
		c.Sync.DiscoveryInterval = 5 * time.Minute
	}
	if c.SQLite.MemoryLimit == 0 {
		c.SQLite.MemoryLimit = index.DefaultMemoryLimit
	}
	if c.SQLite.QueryMemory == 0 {
		c.SQLite.QueryMemory = index.DefaultQueryMemory
	}
	if c.Telemetry.LogLevel == "" {
		c.Telemetry.LogLevel = "info"
	}
	return c
}

// validate reports every problem with c at once, so an operator can fix them in one go.
func (c Config) validate() error {
	var errs []error
	if c.Listen == c.MetricsListen && !anyPort(c.Listen) {
		errs = append(errs, fmt.Errorf("listen and metrics_listen are both %q: the internal server needs its own address", c.Listen))
	}
	if c.GitHub.AppID <= 0 {
		errs = append(errs, errors.New("github.app_id is required"))
	}
	if c.GitHub.PrivateKey == "" {
		errs = append(errs, errors.New("github.private_key (or github.private_key_file) is required"))
	} else if err := gh.CheckPrivateKey([]byte(c.GitHub.PrivateKey)); err != nil {
		errs = append(errs, fmt.Errorf("github.private_key: %w", err))
	}
	for _, id := range c.GitHub.AllowedAccounts {
		if id <= 0 {
			errs = append(errs, fmt.Errorf("github.allowed_accounts: %d isn't an account ID", id))
		}
	}
	if c.GitHub.ClientID == "" || c.GitHub.ClientSecret == "" {
		errs = append(errs, errors.New("github.client_id and github.client_secret are required"))
	}
	errs = append(errs, checkPublicURL(c.PublicURL))
	if c.GitHub.APIURL != "" {
		errs = append(errs, checkGitHubURL("github.api_url", c.GitHub.APIURL, false))
	}
	errs = append(errs, checkGitHubURL("github.git_url", c.GitHub.GitURL, true))
	errs = append(errs, checkGitHubURL("github.oauth_url", c.GitHub.OAuthURL, false))
	switch {
	case c.Auth.Key == "" && c.Auth.Keys == "":
		errs = append(errs, errors.New("auth.key or auth.keys (or auth.key_file or auth.keys_file) is required"))
	case c.Auth.Key != "" && c.Auth.Keys != "":
		errs = append(errs, errors.New("auth.key and auth.keys are both set: use one"))
	default:
		_, err := c.Auth.keyring()
		errs = append(errs, err)
	}
	for _, h := range c.Auth.ClientMetadataHosts {
		if !metadataHost(h) {
			errs = append(errs, fmt.Errorf("auth.client_metadata_hosts: %q isn't a host name in lower case with an optional path (write claude.ai/oauth/, not https://claude.ai/oauth/)", h))
		}
	}
	if c.Auth.SignInDays < 0 || c.Auth.SignInDays > 3650 {
		errs = append(errs, errors.New("auth.sign_in_days must be between 0 (no limit) and 3650"))
	}
	if c.Sync.PollInterval < 0 {
		errs = append(errs, errors.New("sync.poll_interval must be positive"))
	}
	if c.Sync.DiscoveryInterval < 0 {
		errs = append(errs, errors.New("sync.discovery_interval must be positive"))
	}
	if c.SQLite.MemoryLimit < 128 || c.SQLite.MemoryLimit > 1<<20 {
		errs = append(errs, errors.New("sqlite.memory_limit_mib must be between 128 and 1048576 (1 TiB)"))
	}
	if c.SQLite.QueryMemory <= 0 || c.SQLite.QueryMemory > c.SQLite.MemoryLimit*3/4 {
		errs = append(errs, errors.New("sqlite.query_memory_mib must be positive and at most 3/4 of sqlite.memory_limit_mib, so searches and index builds keep some"))
	}
	errs = append(errs, within("instance.", c.Instance.identity().Validate())...)
	errs = append(errs, c.Skills.validate()...)
	_, err := telemetry.ParseLevel(c.Telemetry.LogLevel)
	if err != nil {
		errs = append(errs, fmt.Errorf("telemetry.log_level: %w", err))
	}
	return errors.Join(errs...)
}

// joinedError is what errors.Join returns.
type joinedError interface {
	error
	Unwrap() []error
}

// within puts each of err's joined errors in the configuration section prefix names.
func within(prefix string, err error) []error {
	if err == nil {
		return nil
	}
	errs := []error{err}
	joined, ok := errors.AsType[joinedError](err)
	if ok {
		errs = joined.Unwrap()
	}
	out := make([]error, 0, len(errs))
	for _, e := range errs {
		out = append(out, fmt.Errorf("%s%w", prefix, e))
	}
	return out
}

// anyPort reports whether addr asks for a port picked by the system, which is different every time.
func anyPort(addr string) bool {
	_, port, err := net.SplitHostPort(addr)
	return err == nil && port == "0"
}

// checkPublicURL requires https, except for a local address during development.
func checkPublicURL(raw string) error {
	if raw == "" {
		return errors.New("public_url is required")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return fmt.Errorf("public_url %q isn't a plain URL", raw)
	}
	if u.Path != "" {
		return fmt.Errorf("public_url %q must not have a path: speki's routes are at the root", raw)
	}
	if !secureScheme(u) {
		return fmt.Errorf("public_url %q must be https", raw)
	}
	return nil
}

// checkGitHubURL requires https, except on a loopback host, so tokens and the client secret never cross
// the network in the clear. localPath also accepts an absolute local path, which never leaves the machine.
func checkGitHubURL(key, raw string, localPath bool) error {
	// "//host/..." is absolute to filepath but a network path to git.
	if localPath && filepath.IsAbs(raw) && !strings.HasPrefix(raw, "//") {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return fmt.Errorf("%s %q isn't a plain URL", key, raw)
	}
	if !secureScheme(u) {
		return fmt.Errorf("%s %q must be https", key, raw)
	}
	return nil
}

// secureScheme reports whether u is https, or http on a loopback host.
func secureScheme(u *url.URL) bool {
	switch u.Scheme {
	case "https":
		return true
	case "http":
		host := u.Hostname()
		if strings.EqualFold(host, "localhost") {
			return true
		}
		ip := net.ParseIP(host)
		return ip != nil && ip.IsLoopback()
	}
	return false
}

// metadataHost reports whether h is a lowercase host name, optionally followed by a path prefix without
// dot segments, a query or a fragment.
func metadataHost(h string) bool {
	host, path, _ := strings.Cut(h, "/")
	if host == "" || strings.ContainsAny(host, ":@ ") || host != strings.ToLower(host) || strings.HasSuffix(host, ".") ||
		strings.ContainsAny(path, "?#%;\\ ") {
		return false
	}
	for seg := range strings.SplitSeq(path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}
