// Internal: the URL forms a test can't fetch through the fake host, such as an empty port, are checked here.
package oauth

import "testing"

func TestMetadataURLAllowed(t *testing.T) {
	t.Parallel()
	allowed := []string{"claude.ai/oauth/", "example.com"}
	testCases := []struct {
		name string
		url  string
		want bool
	}{
		{name: "under the prefix", url: "https://claude.ai/oauth/client.json", want: true},
		{name: "the prefix itself", url: "https://claude.ai/oauth", want: true},
		{name: "bare host allowed", url: "https://example.com/any/path", want: true},
		{name: "outside the prefix", url: "https://claude.ai/other.json"},
		{name: "prefix as part of a segment", url: "https://claude.ai/oauthx/client.json"},
		{name: "encoded slash", url: "https://claude.ai/oauth%2Fx"},
		{name: "encoded prefix letter", url: "https://claude.ai/%6Fauth/x"},
		{name: "double-encoded dot segment", url: "https://claude.ai/oauth/%252e%252e/x"},
		{name: "encoded NUL", url: "https://claude.ai/oauth/x%00"},
		{name: "dot segment", url: "https://claude.ai/oauth/../x"},
		{name: "path parameter", url: "https://claude.ai/oauth/x;y"},
		{name: "backslash", url: "https://claude.ai/oauth/..\\x"},
		{name: "fragment", url: "https://claude.ai/oauth/x#y"},
		{name: "empty fragment", url: "https://claude.ai/oauth/x#"},
		{name: "query", url: "https://claude.ai/oauth/x?y"},
		{name: "empty query", url: "https://claude.ai/oauth/x?"},
		{name: "port", url: "https://claude.ai:8443/oauth/x"},
		{name: "empty port", url: "https://claude.ai:/oauth/x"},
		{name: "user info", url: "https://u@claude.ai/oauth/x"},
		{name: "http", url: "http://claude.ai/oauth/x"},
		{name: "host in upper case", url: "https://CLAUDE.AI/oauth/x"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			if got := metadataURLAllowed(testCase.url, allowed); got != testCase.want {
				t.Errorf("metadataURLAllowed(%q): got %v, want %v", testCase.url, got, testCase.want)
			}
		})
	}
}
