package ghclient

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

func TestGetPullRequestParsesURL(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/pulls/42" {
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"html_url": "https://github.com/o/r/pull/42",
			"number":   42,
			"title":    "Fix paging",
			"body":     "Fixes the last page.",
			"head":     map[string]any{"sha": "abc123", "ref": "ABC-1-fix"},
		})
	})

	got, err := c.GetPullRequest(context.Background(), "https://github.com/o/r/pull/42/files")
	if err != nil {
		t.Fatalf("GetPullRequest() returned error: %v", err)
	}

	want := models.PullRequestSummary{
		URL:          "https://github.com/o/r/pull/42",
		RepoFullName: "o/r",
		Number:       42,
		Title:        "Fix paging",
		HeadSHA:      "abc123",
		Body:         "Fixes the last page.",
		Branch:       "ABC-1-fix",
	}
	if got != want {
		t.Errorf("summary = %+v\nwant %+v", got, want)
	}
}

func TestParsePRURLAcceptsVariants(t *testing.T) {
	for _, in := range []string{
		"https://github.com/o/r/pull/42",
		"https://github.com/o/r/pull/42/",
		"https://github.com/o/r/pull/42/files",
	} {
		owner, repo, number, err := parsePRURL(in)
		if err != nil {
			t.Errorf("parsePRURL(%q) returned error: %v", in, err)
			continue
		}
		if owner != "o" || repo != "r" || number != 42 {
			t.Errorf("parsePRURL(%q) = %q, %q, %d; want o, r, 42", in, owner, repo, number)
		}
	}
}

func TestGetPullRequestRejectsMalformedURL(t *testing.T) {
	var calls atomic.Int32

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})

	for _, in := range []string{
		"https://github.com/o/r/issues/42",
		"https://github.com/o/r/pull/abc",
		"https://github.com/o/r/pull/42/commits",
		"https://gitlab.com/o/r/pull/42",
		"not a url",
	} {
		_, err := c.GetPullRequest(context.Background(), in)
		if err == nil {
			t.Errorf("GetPullRequest(%q) returned nil error", in)
			continue
		}
		if !strings.Contains(err.Error(), in) {
			t.Errorf("GetPullRequest(%q) error %q does not name the URL", in, err)
		}
	}

	if n := calls.Load(); n != 0 {
		t.Errorf("server saw %d requests, want 0", n)
	}
}
