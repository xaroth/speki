package mcpserver_test

// Contract tests for the go-sdk behaviour the MCP skills extension relies on. They use a test-only server
// served the way Handler serves speki's, so an SDK upgrade that breaks any of it fails here first.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const skillsExtension = "io.modelcontextprotocol/skills"

type skillsListParams struct {
	mcp.ParamsBase
}

type skillsListResult struct {
	mcp.ResultBase
	mcp.Cacheable
	ResultType string   `json:"resultType"`
	Skills     []string `json:"skills"`
	Login      string   `json:"login"` // what the handler found in its context
}

type middlewareKey struct{}

// exchange is one HTTP round trip as the client saw it on the wire.
type exchange struct {
	method   string
	response []byte
}

// recorder keeps every request's JSON-RPC method and response body.
type recorder struct {
	mu        sync.Mutex
	exchanges []exchange
}

func (rec *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	var method string
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		var msg struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &msg)
		method = msg.Method
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		return nil, err
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	rec.mu.Lock()
	rec.exchanges = append(rec.exchanges, exchange{method: method, response: body})
	rec.mu.Unlock()
	return res, nil
}

// result returns the raw JSON-RPC result of the last request for method.
func (rec *recorder) result(tb testing.TB, method string) map[string]json.RawMessage {
	tb.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for i := len(rec.exchanges) - 1; i >= 0; i-- {
		if rec.exchanges[i].method != method {
			continue
		}
		var msg struct {
			Result map[string]json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(rec.exchanges[i].response, &msg); err != nil {
			tb.Fatalf("decode %s response %q: %v", method, rec.exchanges[i].response, err)
		}
		return msg.Result
	}
	tb.Fatalf("no %s request on the wire", method)
	return nil
}

// newSkillsSession serves a skills-shaped server through the stateless JSON handler, behind a middleware
// that puts a value in the request context as speki's grant middleware does, and connects a client on
// the newest protocol.
func newSkillsSession(tb testing.TB) (*mcp.ClientSession, *recorder) {
	tb.Helper()
	// Setting Capabilities drops the SDK default of logging, which speki advertises today.
	caps := &mcp.ServerCapabilities{Logging: &mcp.LoggingCapabilities{}} //nolint:staticcheck // deprecated in 2026-07-28, still served
	caps.AddExtension(skillsExtension, nil)
	srv := mcp.NewServer(&mcp.Implementation{Name: "speki", Version: "test"}, &mcp.ServerOptions{
		Capabilities: caps,
		SetCacheable: func(_ context.Context, req mcp.Request, c *mcp.Cacheable) {
			if _, ok := req.(*mcp.ReadResourceRequest); ok {
				c.CacheScope = "private"
			}
		},
	})
	srv.AddResourceTemplate(
		&mcp.ResourceTemplate{Name: "skill", URITemplate: "skill://{+path}"},
		func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			if req.Params.URI != "skill://deploy/SKILL.md" {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{{URI: req.Params.URI, Text: "# Deploy"}},
			}, nil
		},
	)
	err := mcp.AddReceivingCustomMethod(srv, "skills/list",
		func(ctx context.Context, _ *mcp.ServerSession, _ *skillsListParams) (*skillsListResult, error) {
			login, _ := ctx.Value(middlewareKey{}).(string)
			return &skillsListResult{
				Cacheable:  mcp.Cacheable{TTLMs: 60000, CacheScope: "private"},
				ResultType: "complete",
				Skills:     []string{"deploy"},
				Login:      login,
			}, nil
		})
	if err != nil {
		tb.Fatalf("register skills/list: %v", err)
	}

	var h http.Handler = mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)
	inner := h
	h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), middlewareKey{}, "octocat")))
	})
	ts := httptest.NewServer(h)
	tb.Cleanup(ts.Close)

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	err = mcp.AddSendingCustomMethod[*skillsListParams, *skillsListResult](client, "skills/list")
	if err != nil {
		tb.Fatalf("register skills/list on the client: %v", err)
	}
	rec := &recorder{}
	cs, err := client.Connect(tb.Context(), &mcp.StreamableClientTransport{
		Endpoint:   ts.URL,
		HTTPClient: &http.Client{Transport: rec},
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		tb.Fatalf("connect: %v", err)
	}
	tb.Cleanup(func() { _ = cs.Close() })
	return cs, rec
}

func TestSkillsSDK_Discover(t *testing.T) {
	t.Parallel()
	cs, rec := newSkillsSession(t)

	rec.result(t, "server/discover")
	if got := cs.InitializeResult().ProtocolVersion; got != "2026-07-28" {
		t.Errorf("got protocol %q, want 2026-07-28 negotiated through server/discover", got)
	}
	caps := cs.InitializeResult().Capabilities
	if _, ok := caps.Extensions[skillsExtension]; !ok {
		t.Errorf("got extensions %v, want %s", caps.Extensions, skillsExtension)
	}
	if caps.Resources == nil {
		t.Error("got no resources capability, want one")
	}
	if caps.Logging == nil { //nolint:staticcheck // deprecated in 2026-07-28, still served
		t.Error("got no logging capability, want one")
	}
}

func TestSkillsSDK_CustomMethod(t *testing.T) {
	t.Parallel()
	cs, rec := newSkillsSession(t)

	got, err := mcp.CallCustomMethod[*skillsListParams, *skillsListResult](t.Context(), cs, "skills/list", &skillsListParams{})
	if err != nil {
		t.Fatalf("skills/list: %v", err)
	}
	if diff := cmp.Diff([]string{"deploy"}, got.Skills); diff != "" {
		t.Errorf("skills (-want +got):\n%s", diff)
	}
	if got.Login != "octocat" {
		t.Errorf("got context value %q in the handler, want %q set by HTTP middleware", got.Login, "octocat")
	}

	wire := rec.result(t, "skills/list")
	want := map[string]string{
		"resultType": `"complete"`,
		"ttlMs":      `60000`,
		"cacheScope": `"private"`,
	}
	for key, value := range want {
		if string(wire[key]) != value {
			t.Errorf("got %s %s on the wire, want %s", key, wire[key], value)
		}
	}
}

func TestSkillsSDK_ReadResource(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name     string
		uri      string
		wantCode int64 // 0 for success
	}{
		{name: "found", uri: "skill://deploy/SKILL.md"},
		{name: "unknown path", uri: "skill://nope/SKILL.md", wantCode: jsonrpc.CodeInvalidParams},
		{name: "unknown scheme", uri: "other://deploy/SKILL.md", wantCode: jsonrpc.CodeInvalidParams},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			cs, rec := newSkillsSession(t)

			_, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: testCase.uri})
			if testCase.wantCode == 0 {
				if err != nil {
					t.Fatalf("read %s: %v", testCase.uri, err)
				}
				wire := rec.result(t, "resources/read")
				if string(wire["cacheScope"]) != `"private"` {
					t.Errorf("got cacheScope %s, want \"private\" from SetCacheable", wire["cacheScope"])
				}
				return
			}
			rpcErr, ok := errors.AsType[*jsonrpc.Error](err)
			if !ok {
				t.Fatalf("got error %v, want a JSON-RPC error", err)
			}
			if rpcErr.Code != testCase.wantCode {
				t.Errorf("got code %d, want %d", rpcErr.Code, testCase.wantCode)
			}
			if !strings.Contains(string(rpcErr.Data), testCase.uri) {
				t.Errorf("got data %s, want it to name %s", rpcErr.Data, testCase.uri)
			}
		})
	}
}
