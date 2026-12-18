package service_test

import (
	"net"
	"strings"
	"testing"

	"github.com/xaroth/speki/service"
)

func TestNew(t *testing.T) {
	t.Parallel()
	base := validConfig(t)
	with := func(change func(*service.Config)) service.Config {
		c := base
		change(&c)
		return c
	}
	testCases := []struct {
		name string
		cfg  service.Config
		want []string // in the error; none for a config New takes
	}{
		{name: "key file", cfg: base},
		{name: "single key", cfg: with(func(c *service.Config) { c.Auth = service.Auth{Key: testSecret()} })},
		{
			name: "every problem at once",
			cfg:  service.Config{Listen: ":1", MetricsListen: ":1", Telemetry: service.Telemetry{LogLevel: "loud"}},
			want: []string{"metrics_listen", "log_level", "app_id", "private_key", "client_id", "public_url", "auth.keys"},
		},
		{
			name: "bad keys reported together",
			cfg: with(func(c *service.Config) {
				c.GitHub.PrivateKey, c.Auth.Keys, c.Telemetry.LogLevel = "not a key", "keys: []", "loud"
			}),
			want: []string{"github.private_key", "auth.keys", "log_level"},
		},
		{
			name: "same address by default",
			cfg:  with(func(c *service.Config) { c.Listen = ":9090" }),
			want: []string{"metrics_listen"},
		},
		{
			name: "query memory over 3/4 of the limit",
			cfg:  with(func(c *service.Config) { c.SQLite.MemoryLimit, c.SQLite.QueryMemory = 512, 400 }),
			want: []string{"sqlite.query_memory_mib"},
		},
		{
			name: "tiny memory limit",
			cfg:  with(func(c *service.Config) { c.SQLite.MemoryLimit = 64 }),
			want: []string{"sqlite.memory_limit_mib"},
		},
		{
			name: "plain http public URL",
			cfg:  with(func(c *service.Config) { c.PublicURL = "http://speki.example.com" }),
			want: []string{"https"},
		},
		{
			name: "plain http GitHub URLs",
			cfg: with(func(c *service.Config) {
				c.GitHub.APIURL, c.GitHub.GitURL, c.GitHub.OAuthURL = "http://ghe.example.com/api/v3", "http://ghe.example.com", "http://ghe.example.com"
			}),
			want: []string{"github.api_url", "github.git_url", "github.oauth_url", "must be https"},
		},
		{
			name: "GitHub URLs that aren't URLs",
			cfg: with(func(c *service.Config) {
				c.GitHub.APIURL, c.GitHub.GitURL, c.GitHub.OAuthURL = "api.github.com", "relative/path", "https://user:pw@github.com"
			}),
			want: []string{"github.api_url", "github.git_url", "github.oauth_url", "isn't a plain URL"},
		},
		{
			name: "https and loopback GitHub URLs",
			cfg: with(func(c *service.Config) {
				c.GitHub.APIURL, c.GitHub.OAuthURL = "https://ghe.example.com/api/v3", "http://[::1]:8000"
			}),
		},
		{
			name: "loopback look-alikes",
			cfg: with(func(c *service.Config) {
				c.GitHub.APIURL, c.GitHub.GitURL, c.GitHub.OAuthURL = "http://127.0.0.1@evil.com", "//evil.com/x", "http://localhost.evil.com"
			}),
			want: []string{"github.api_url", "github.git_url", "github.oauth_url"},
		},
		{
			name: "loopback in upper case and IPv6",
			cfg: with(func(c *service.Config) {
				c.GitHub.APIURL, c.GitHub.GitURL, c.GitHub.OAuthURL = "http://LOCALHOST:8000", "http://[::1]:8000", "http://127.0.0.2"
			}),
		},
		{
			name: "plain http loopback public URL",
			cfg:  with(func(c *service.Config) { c.PublicURL = "http://127.0.0.1:8080" }),
		},
		{
			name: "bad single key",
			cfg:  with(func(c *service.Config) { c.Auth.Keys, c.Auth.Key = "", "c2hvcnQ=" }),
			want: []string{"auth.key:", "at least 32"},
		},
		{
			name: "single key and key file",
			cfg:  with(func(c *service.Config) { c.Auth.Key = testSecret() }),
			want: []string{"auth.key and auth.keys are both set"},
		},
		{
			name: "bad metadata hosts",
			cfg: with(func(c *service.Config) {
				c.Auth.ClientMetadataHosts = []string{"https://claude.ai", "Claude.ai", "claude.ai.", "claude.ai/oauth/../x", "claude.ai/oauth?x", "claude.ai/oauth;x"}
			}),
			want: []string{
				"client_metadata_hosts: \"https://claude.ai\"", "\"Claude.ai\"", "\"claude.ai.\"", "\"claude.ai/oauth/../x\"",
				"\"claude.ai/oauth?x\"", "\"claude.ai/oauth;x\"",
			},
		},
		{
			name: "metadata hosts with and without a path",
			cfg: with(func(c *service.Config) {
				c.Auth.ClientMetadataHosts = []string{"claude.ai", "claude.ai/oauth/", "example.com/oauth/client.json"}
			}),
		},
		{
			name: "negative sign-in days",
			cfg:  with(func(c *service.Config) { c.Auth.SignInDays = -1 }),
			want: []string{"auth.sign_in_days"},
		},
		{
			name: "account ID that isn't one",
			cfg:  with(func(c *service.Config) { c.GitHub.AllowedAccounts = []int64{0} }),
			want: []string{"allowed_accounts"},
		},
		{
			name: "bad instance",
			cfg: with(func(c *service.Config) {
				c.Instance = service.Instance{Name: "Work!", Title: "hidden\u202etext", Description: "tag\U000E0041"}
			}),
			want: []string{"instance.name:", "instance.title must", "instance.description must"},
		},
		{
			name: "skill vaults",
			cfg: with(func(c *service.Config) {
				c.Skills.Vaults = []service.SkillVault{
					{Repo: "acme/platform-skills"},
					{Repo: "Acme-2/speki.infra_x", Frontmatter: []string{"allowed-tools", "x2"}},
				}
			}),
		},
		{
			name: "skill vaults that aren't repositories",
			cfg: with(func(c *service.Config) {
				c.Skills.Vaults = []service.SkillVault{
					{Repo: ""},
					{Repo: "acme"},
					{Repo: "acme/"},
					{Repo: "-acme/skills"},
					{Repo: "acme/a/b"},
					{Repo: "acme/.."},
					{Repo: "https://github.com/acme/skills"},
				}
			}),
			want: []string{`"" isn't`, `"acme" isn't`, `"acme/" isn't`, `"-acme/skills" isn't`, `"acme/a/b" isn't`, `"acme/.." isn't`, `"https://github.com/acme/skills" isn't`},
		},
		{
			name: "skill vault twice",
			cfg: with(func(c *service.Config) {
				c.Skills.Vaults = []service.SkillVault{{Repo: "acme/skills"}, {Repo: "Acme/Skills"}}
			}),
			want: []string{"skills.vaults: Acme/Skills is listed twice"},
		},
		{
			name: "bad skill frontmatter keys",
			cfg: with(func(c *service.Config) {
				c.Skills.Vaults = []service.SkillVault{{Repo: "acme/skills", Frontmatter: []string{"", "Allowed-Tools", "allowed_tools", "hooks", "hooks"}}}
			}),
			want: []string{`frontmatter key ""`, `"Allowed-Tools"`, `"allowed_tools"`, "frontmatter key hooks is listed twice"},
		},
		{
			name: "negative interval",
			cfg:  with(func(c *service.Config) { c.Sync.DiscoveryInterval = -1 }),
			want: []string{"sync.discovery_interval"},
		},
		{
			name: "redis not answering",
			cfg:  with(func(c *service.Config) { c.Redis.URL = "redis://" + hangUp(t) + "?max_retries=-1" }),
			want: []string{"redis.url"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, err := create(testCase.cfg, discardLogger())
			if len(testCase.want) == 0 {
				if err != nil {
					t.Fatalf("got %v, want no error", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("got no error, want one mentioning %q", testCase.want)
			}
			for _, w := range testCase.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("got error %q, want it to mention %q", err, w)
				}
			}
		})
	}
}

// hangUp listens for connections and closes each one straight away, so a client fails fast rather than
// retrying a refused dial.
func hangUp(tb testing.TB) string {
	tb.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	return ln.Addr().String()
}
