package ghclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	c := New("ghp_test", "my-team", 14, 5*time.Second)
	c.BaseURL = srv.URL
	c.RetryDelay = 0
	return c
}

func TestSearchQueryShape(t *testing.T) {
	c := New("ghp_test", "my-team", 14, time.Second)
	c.Now = func() time.Time { return time.Date(2026, 7, 29, 0, 0, 0, 0, time.UTC) }

	got := c.searchQuery()

	for _, want := range []string{
		"is:pr",
		"is:open",
		"-is:draft",
		"-author:@me",
		"team-review-requested:my-team",
		"created:>=2026-07-15",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("searchQuery() = %q, missing %q", got, want)
		}
	}
}

func TestRepoFromURL(t *testing.T) {
	tests := []struct {
		in      string
		owner   string
		repo    string
		wantErr bool
	}{
		{"https://api.github.com/repos/spothero/widgets", "spothero", "widgets", false},
		{"https://api.github.com/repos/o/r/", "o", "r", false},
		{"https://api.github.com/nonsense", "", "", true},
		{"", "", "", true},
	}
	for _, tt := range tests {
		owner, repo, err := repoFromURL(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("repoFromURL(%q) returned nil error, want failure", tt.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("repoFromURL(%q) returned error: %v", tt.in, err)
			continue
		}
		if owner != tt.owner || repo != tt.repo {
			t.Errorf("repoFromURL(%q) = %q/%q, want %q/%q", tt.in, owner, repo, tt.owner, tt.repo)
		}
	}
}

func TestListTeamReviewRequestsBuildsSummaries(t *testing.T) {
	var gotAuth, gotAccept, gotQuery string

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search/issues":
			gotAuth = r.Header.Get("Authorization")
			gotAccept = r.Header.Get("Accept")
			gotQuery = r.URL.Query().Get("q")
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{
					"html_url":       "https://github.com/spothero/widgets/pull/12",
					"number":         12,
					"title":          "Fix pagination",
					"repository_url": "https://api.github.com/repos/spothero/widgets",
					"pull_request":   map[string]any{"url": "x"},
				}},
			})
		case r.URL.Path == "/repos/spothero/widgets/pulls/12":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"body": "Fixes the last page.",
				"head": map[string]any{"sha": "abc123", "ref": "ABC-1-fix"},
			})
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	got, err := c.ListTeamReviewRequests(context.Background())
	if err != nil {
		t.Fatalf("ListTeamReviewRequests() returned error: %v", err)
	}

	if gotAuth != "Bearer ghp_test" {
		t.Errorf("Authorization header = %q, want Bearer ghp_test", gotAuth)
	}
	if gotAccept != "application/vnd.github+json" {
		t.Errorf("Accept header = %q, unexpected", gotAccept)
	}
	if !strings.Contains(gotQuery, "team-review-requested:my-team") {
		t.Errorf("q = %q, missing the team filter", gotQuery)
	}

	if len(got) != 1 {
		t.Fatalf("returned %d summaries, want 1", len(got))
	}
	want := models.PullRequestSummary{
		URL:          "https://github.com/spothero/widgets/pull/12",
		RepoFullName: "spothero/widgets",
		Number:       12,
		Title:        "Fix pagination",
		HeadSHA:      "abc123",
		Body:         "Fixes the last page.",
		Branch:       "ABC-1-fix",
	}
	if got[0] != want {
		t.Errorf("summary = %+v\nwant %+v", got[0], want)
	}
}

func TestListTeamReviewRequestsRetriesOnServerError(t *testing.T) {
	var searchCalls int

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search/issues" {
			searchCalls++
			if searchCalls == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})

	got, err := c.ListTeamReviewRequests(context.Background())
	if err != nil {
		t.Fatalf("ListTeamReviewRequests() returned error after retry: %v", err)
	}
	if searchCalls != 2 {
		t.Errorf("search endpoint called %d times, want 2 (one failure + one retry)", searchCalls)
	}
	if len(got) != 0 {
		t.Errorf("returned %d summaries, want 0", len(got))
	}
}

func TestListTeamReviewRequestsDoesNotRetryOn401(t *testing.T) {
	var searchCalls int

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		searchCalls++
		w.WriteHeader(http.StatusUnauthorized)
	})

	if _, err := c.ListTeamReviewRequests(context.Background()); err == nil {
		t.Fatal("ListTeamReviewRequests() returned nil error on 401")
	}
	if searchCalls != 1 {
		t.Errorf("search endpoint called %d times, want 1 (401 is not retryable)", searchCalls)
	}
}
