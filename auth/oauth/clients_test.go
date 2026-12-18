package oauth_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// A metadata document that couldn't be fetched isn't fetched again for a while: a minute when it's
// missing or wrong, a few seconds when its host had a blip.
func TestMetadataFailuresAreRemembered(t *testing.T) {
	t.Parallel()
	const doc = "https://claude.ai/oauth/other.json"
	testCases := []struct {
		name    string
		serve   http.HandlerFunc
		wantFor time.Duration
	}{
		{name: "wrong document", serve: document(claudeClient, claudeCallback), wantFor: time.Minute},
		{name: "missing document", serve: status(http.StatusNotFound), wantFor: time.Minute},
		{name: "host failing", serve: status(http.StatusServiceUnavailable), wantFor: 10 * time.Second},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t)
				e.docs.serve(doc, testCase.serve)
				authorize := authorizeURL(doc, claudeCallback, nil)
				steps := []struct {
					name        string
					sleep       time.Duration
					wantStatus  int
					wantFetches int
				}{
					{name: "first", wantStatus: http.StatusBadRequest, wantFetches: 1},
					{name: "just before the failure runs out", sleep: testCase.wantFor - time.Second, wantStatus: http.StatusBadRequest, wantFetches: 1},
					{name: "once it ran out", sleep: time.Second, wantStatus: http.StatusOK, wantFetches: 2},
				}
				for _, step := range steps {
					if step.name == "just before the failure runs out" {
						e.docs.serve(doc, document(doc, claudeCallback))
					}
					time.Sleep(step.sleep)
					if got := e.do(t, authorize, nil).Code; got != step.wantStatus {
						t.Errorf("%s: got status %d, want %d", step.name, got, step.wantStatus)
					}
					if got := e.docs.count(doc); got != step.wantFetches {
						t.Errorf("%s: got %d fetches, want %d", step.name, got, step.wantFetches)
					}
				}
			})
		})
	}
}

// A document fetched before is refetched in the background, on fetch slots of its own, and is still used
// for an hour past its time while its host can't be reached. A document that's gone isn't used any more.
func TestKnownMetadataDocument(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t)
		good := e.docs.docs[claudeClient]
		hang := make(chan struct{})
		var wg sync.WaitGroup
		defer func() {
			close(hang)
			wg.Wait()
		}()
		takeSlots := func() {
			for i := range 4 {
				u := fmt.Sprintf("https://claude.ai/oauth/hang-%d.json", i)
				e.docs.serve(u, func(http.ResponseWriter, *http.Request) { <-hang })
				wg.Go(func() { e.do(t, authorizeURL(u, claudeCallback, nil), nil) })
			}
		}
		steps := []struct {
			name        string
			before      func()
			serve       http.HandlerFunc
			clientID    string
			sleep       time.Duration
			wantStatus  int
			wantWait    time.Duration
			wantFetches int // of the known document
		}{
			{name: "first sign-in", wantStatus: http.StatusOK, wantFetches: 1},
			{name: "unknown document while every slot is taken", before: takeSlots, clientID: "https://claude.ai/oauth/new.json",
				wantStatus: http.StatusBadRequest, wantWait: 2 * time.Second, wantFetches: 1},
			{name: "expired, refetched in the background on a slot of its own", sleep: 10 * time.Minute, wantStatus: http.StatusOK, wantFetches: 2},
			{name: "refetched", wantStatus: http.StatusOK, wantFetches: 2},
			{name: "host failing, old document holds", serve: status(http.StatusServiceUnavailable), sleep: 10 * time.Minute, wantStatus: http.StatusOK, wantFetches: 3},
			{name: "failure remembered, old document holds", wantStatus: http.StatusOK, wantFetches: 3},
			{name: "an hour past its time", sleep: time.Hour, wantStatus: http.StatusBadRequest, wantFetches: 4},
			{name: "host back", serve: good, sleep: 10 * time.Second, wantStatus: http.StatusOK, wantFetches: 5},
			{name: "gone, old document used while refetching", serve: status(http.StatusNotFound), sleep: 10 * time.Minute, wantStatus: http.StatusOK, wantFetches: 6},
			{name: "gone", wantStatus: http.StatusBadRequest, wantFetches: 6},
		}
		for _, step := range steps {
			if step.before != nil {
				step.before()
				synctest.Wait()
			}
			if step.serve != nil {
				e.docs.serve(claudeClient, step.serve)
			}
			time.Sleep(step.sleep)
			clientID := step.clientID
			if clientID == "" {
				clientID = claudeClient
			}
			start := time.Now()
			got := e.do(t, authorizeURL(clientID, claudeCallback, nil), nil).Code
			if waited := time.Since(start); waited != step.wantWait {
				t.Errorf("%s: got an answer after %v, want %v", step.name, waited, step.wantWait)
			}
			synctest.Wait() // for the background refetch
			if got != step.wantStatus {
				t.Errorf("%s: got status %d, want %d", step.name, got, step.wantStatus)
			}
			if n := e.docs.count(claudeClient); n != step.wantFetches {
				t.Errorf("%s: got %d fetches, want %d", step.name, n, step.wantFetches)
			}
		}
	})
}

// Requests for one document share a fetch. One that leaves stops waiting, without failing the fetch for
// the others.
func TestMetadataFetchesAreShared(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t)
		const doc = "https://claude.ai/oauth/shared.json"
		release := make(chan struct{})
		serve := document(doc, claudeCallback)
		e.docs.serve(doc, func(w http.ResponseWriter, r *http.Request) {
			<-release
			serve(w, r)
		})
		authorize := authorizeURL(doc, claudeCallback, nil)
		var wg sync.WaitGroup
		statuses := make(chan int, 8)
		for range 8 {
			wg.Go(func() { statuses <- e.do(t, authorize, nil).Code })
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if got := e.doCtx(t, ctx, authorize, nil).Code; got != http.StatusBadRequest {
			t.Errorf("request that left: got %d, want 400", got)
		}
		close(release)
		wg.Wait()
		close(statuses)
		for got := range statuses {
			if got != http.StatusOK {
				t.Errorf("got status %d, want 200", got)
			}
		}
		if n := e.docs.count(doc); n != 1 {
			t.Errorf("got %d fetches, want 1", n)
		}
	})
}

// Metadata documents are only fetched from under an allowed host and path, and only used when served as
// JSON.
func TestMetadataDocumentLocation(t *testing.T) {
	t.Parallel()
	const localhostCallback = "http://localhost/callback"
	testCases := []struct {
		name        string
		hosts       []string // the default when nil
		clientID    string
		contentType string // application/json when empty, none when "-"
		redirects   []string
		redirectURI string
		wantStatus  int
		wantFetches int
	}{
		{name: "under the default prefix", clientID: claudeClient, wantStatus: http.StatusOK, wantFetches: 1},
		{name: "outside the prefix", clientID: "https://claude.ai/other.json", wantStatus: http.StatusBadRequest},
		{name: "prefix matches whole segments only", clientID: "https://claude.ai/oauthx/client.json", wantStatus: http.StatusBadRequest},
		{name: "dot segments", clientID: "https://claude.ai/oauth/../other.json", wantStatus: http.StatusBadRequest},
		{name: "encoded dot segments", clientID: "https://claude.ai/oauth/%2e%2e/other.json", wantStatus: http.StatusBadRequest},
		{name: "backslash", clientID: "https://claude.ai/oauth/..%5Cother.json", wantStatus: http.StatusBadRequest},
		{name: "another port", clientID: "https://claude.ai:8443/oauth/client.json", wantStatus: http.StatusBadRequest},
		{name: "whole host allowed", hosts: []string{"claude.ai"}, clientID: "https://claude.ai/other.json", wantStatus: http.StatusOK, wantFetches: 1},
		{name: "one document allowed", hosts: []string{"claude.ai/oauth/client.json"}, clientID: claudeClient, wantStatus: http.StatusOK, wantFetches: 1},
		{name: "JSON with a charset", clientID: claudeClient, contentType: "application/json; charset=utf-8", wantStatus: http.StatusOK, wantFetches: 1},
		{name: "served as HTML", clientID: claudeClient, contentType: "text/html", wantStatus: http.StatusBadRequest, wantFetches: 1},
		{name: "no content type", clientID: claudeClient, contentType: "-", wantStatus: http.StatusBadRequest, wantFetches: 1},
		{
			name:     "localhost on any port, as Claude Code's document lists it",
			clientID: claudeClient, redirects: []string{localhostCallback, "http://127.0.0.1/callback"},
			redirectURI: "http://localhost:54321/callback", wantStatus: http.StatusOK, wantFetches: 1,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			var opts []option
			if testCase.hosts != nil {
				opts = append(opts, withMetadataHosts(testCase.hosts...))
			}
			e := newEnv(t, opts...)
			redirects := testCase.redirects
			if redirects == nil {
				redirects = []string{claudeCallback}
			}
			serve := document(testCase.clientID, redirects...)
			e.docs.serve(testCase.clientID, func(w http.ResponseWriter, r *http.Request) {
				switch testCase.contentType {
				case "":
				case "-":
					w.Header()["Content-Type"] = nil // no sniffing either
					_ = json.NewEncoder(w).Encode(map[string]any{"client_id": testCase.clientID, "redirect_uris": redirects})
					return
				default:
					w.Header().Set("Content-Type", testCase.contentType)
					_ = json.NewEncoder(w).Encode(map[string]any{"client_id": testCase.clientID, "redirect_uris": redirects})
					return
				}
				serve(w, r)
			})
			redirectURI := testCase.redirectURI
			if redirectURI == "" {
				redirectURI = redirects[0]
			}
			rec := e.do(t, authorizeURL(testCase.clientID, redirectURI, nil), nil)
			if rec.Code != testCase.wantStatus {
				t.Errorf("got status %d, want %d: %s", rec.Code, testCase.wantStatus, rec.Body)
			}
			if got := e.docs.count(testCase.clientID); got != testCase.wantFetches {
				t.Errorf("got %d fetches, want %d", got, testCase.wantFetches)
			}
		})
	}
}
