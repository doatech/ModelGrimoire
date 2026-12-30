package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeGitHub answers releases/tags/v0.9.2 with tag (404 when ""), and
// releases/latest with v0.9.1 for the first lagging asks, then with v0.9.2.
func fakeGitHub(t *testing.T, tag string, lagging int32) github {
	t.Helper()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/tags/v0.9.2":
			if tag == "" {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, tag)
		case "/releases/latest":
			if asked.Add(1) <= lagging {
				fmt.Fprint(w, `{"tag_name":"v0.9.1","draft":false}`)
				return
			}
			fmt.Fprint(w, `{"tag_name":"v0.9.2","draft":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return github{base: srv.URL + "/releases", client: srv.Client(), every: time.Millisecond,
		tagFor: 50 * time.Millisecond, latestFor: time.Second}
}

// The check waits for releases/latest to name the release, and says each new
// answer once (#126).
func TestTheCheckWaitsForLatestToNameTheRelease(t *testing.T) {
	gh := fakeGitHub(t, `{"tag_name":"v0.9.2","draft":false}`, 5)
	var out bytes.Buffer
	if err := gh.published(t.Context(), "v0.9.2", &out); err != nil {
		t.Fatal(err)
	}
	want := "GitHub: releases/tags/v0.9.2 is published\n" +
		"GitHub: releases/latest answers 200: v0.9.1, draft false\n" +
		"GitHub: releases/latest answers 200: v0.9.2, draft false\n"
	if out.String() != want {
		t.Errorf("it said:\n%s\nwant:\n%s", out.String(), want)
	}
}

// A release GitHub hides from an anonymous asker, as it does from the app
// when the repository is private, fails the check and says so, rather than
// reading as "nothing newer" (#126).
func TestTheCheckFailsWhenGitHubHidesTheRelease(t *testing.T) {
	for name, tag := range map[string]string{
		"private": "",
		"draft":   `{"tag_name":"v0.9.2","draft":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			err := fakeGitHub(t, tag, 0).published(t.Context(), "v0.9.2", &out)
			if err == nil {
				t.Fatal("it passed")
			}
			if name == "private" && !strings.Contains(err.Error(), "private") {
				t.Errorf("it said %q, not that the repository may be private", err)
			}
			if strings.Contains(out.String(), "latest") {
				t.Errorf("it asked for the latest release before it saw this one:\n%s", out.String())
			}
		})
	}
}

// A 403 says how many anonymous requests GitHub has left: it may be the limit.
func TestTheCheckSaysWhenGitHubLimitsIt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	gh := github{base: srv.URL, client: srv.Client(), every: time.Millisecond, tagFor: 10 * time.Millisecond}
	err := gh.published(t.Context(), "v0.9.2", &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "403, with 0 anonymous requests left") {
		t.Errorf("it said %v", err)
	}
}

// When releases/latest never names the release, the check fails, saying
// what it named.
func TestTheCheckFailsWhenLatestNeverMoves(t *testing.T) {
	gh := fakeGitHub(t, `{"tag_name":"v0.9.2","draft":false}`, 1<<30)
	gh.latestFor = 50 * time.Millisecond
	err := gh.published(t.Context(), "v0.9.2", &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "v0.9.1") {
		t.Errorf("it said %v, not that latest names v0.9.1", err)
	}
}
