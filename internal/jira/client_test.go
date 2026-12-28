package jira

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

func checkKey(t *testing.T, branch, body string, projectKeys []string, want string) {
	t.Helper()
	if got := ExtractKey(branch, body, projectKeys); got != want {
		t.Errorf("ExtractKey(%q, %q, %v) = %q, want %q", branch, body, projectKeys, got, want)
	}
}

func TestExtractKeyFromBranchPrefix(t *testing.T) {
	checkKey(t, "feature/ABC-123-do-thing", "", nil, "ABC-123")
}

func TestExtractKeyFromBranchAnywhere(t *testing.T) {
	checkKey(t, "el/ABC-123/fix-bug", "", nil, "ABC-123")
}

func TestExtractKeyFromBodyWhenBranchEmpty(t *testing.T) {
	checkKey(t, "", "Fixes ABC-456\n\nDetails", nil, "ABC-456")
}

func TestExtractKeyBranchPreferredOverBody(t *testing.T) {
	checkKey(t, "feature/ABC-100-x", "Also ABC-999", nil, "ABC-100")
}

func TestExtractKeyNoMatch(t *testing.T) {
	checkKey(t, "main", "no ticket here", nil, "")
}

func TestExtractKeyLowercaseIgnored(t *testing.T) {
	checkKey(t, "feature/abc-123", "", nil, "")
}

func TestExtractKeyMultiLetterProject(t *testing.T) {
	checkKey(t, "DATA-42-pipeline", "", nil, "DATA-42")
}

func TestExtractKeyVersionStringsNotMatched(t *testing.T) {
	checkKey(t, "fix/V2-api", "", nil, "")
	checkKey(t, "", "Update PY39-1 compat", nil, "")
}

func TestExtractKeyEmptyInputs(t *testing.T) {
	checkKey(t, "main", "", nil, "")
	checkKey(t, "", "ABC-123", nil, "ABC-123")
}

func TestExtractKeyBodyFilteredByProjectKeys(t *testing.T) {
	checkKey(t, "", "Needs UTF-8 support for PROJ-12", []string{"PROJ"}, "PROJ-12")
	checkKey(t, "", "Needs UTF-8 support", []string{"PROJ"}, "")
}

func TestExtractKeyBranchNotFiltered(t *testing.T) {
	checkKey(t, "el/DATA-42-thing", "", []string{"PROJ"}, "DATA-42")
}

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(srv.URL, "a@b.com", "tok", 5*time.Second)
}

func fetchFrom(t *testing.T, key, response string) *models.JiraContext {
	t.Helper()
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(response))
	})
	got, err := c.FetchTicket(context.Background(), key)
	if err != nil {
		t.Fatalf("FetchTicket(%q) error: %v", key, err)
	}
	if got == nil {
		t.Fatalf("FetchTicket(%q) = nil, want a ticket", key)
	}
	return got
}

func TestFetchTicketReturnsContext(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/rest/api/3/issue/ABC-1" {
			t.Errorf("request = %s %s, want GET /rest/api/3/issue/ABC-1", r.Method, r.URL.Path)
		}
		if got := r.URL.Query().Get("fields"); got != "summary,description,parent,issuelinks" {
			t.Errorf("fields = %q", got)
		}
		if email, token, ok := r.BasicAuth(); !ok || email != "a@b.com" || token != "tok" {
			t.Errorf("basic auth = %q, %q, %v", email, token, ok)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept = %q, want application/json", got)
		}
		w.Write([]byte(`{"key":"ABC-1","fields":{"summary":"Add thing","description":"Body of the ticket"}}`))
	})

	got, err := c.FetchTicket(context.Background(), "ABC-1")
	if err != nil {
		t.Fatalf("FetchTicket error: %v", err)
	}
	if got == nil {
		t.Fatal("FetchTicket = nil, want a ticket")
	}
	if got.Key != "ABC-1" || got.Title != "Add thing" {
		t.Errorf("Key, Title = %q, %q", got.Key, got.Title)
	}
	if !strings.Contains(got.Description, "Body") {
		t.Errorf("Description = %q, want it to contain Body", got.Description)
	}
}

func TestFetchTicketNotFound(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	got, err := c.FetchTicket(context.Background(), "MISSING-1")
	if err == nil {
		t.Fatal("want an error for a 404")
	}
	if got != nil {
		t.Errorf("ticket = %+v, want nil", got)
	}
	if !strings.Contains(err.Error(), "MISSING-1") || !strings.Contains(err.Error(), "404") {
		t.Errorf("error = %q, want it to name the key and status", err)
	}
}

func TestFetchTicketEmptyKey(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request to %s", r.URL.Path)
	})

	got, err := c.FetchTicket(context.Background(), "")
	if err == nil {
		t.Error("want an error for an empty key")
	}
	if got != nil {
		t.Errorf("ticket = %+v, want nil", got)
	}
}

func TestFetchTicketNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c := New(srv.URL, "a@b.com", "tok", 5*time.Second)
	srv.Close()

	got, err := c.FetchTicket(context.Background(), "NET-1")
	if err == nil {
		t.Fatal("want an error when the server is unreachable")
	}
	if got != nil {
		t.Errorf("ticket = %+v, want nil", got)
	}
	if !strings.Contains(err.Error(), "NET-1") {
		t.Errorf("error = %q, want it to name the key", err)
	}
}

func TestFetchTicketADFParagraph(t *testing.T) {
	got := fetchFrom(t, "ABC-2", `{
		"key": "ABC-2",
		"fields": {
			"summary": "t",
			"description": {"type": "doc", "content": [
				{"type": "paragraph", "content": [
					{"type": "text", "text": "hello "},
					{"type": "text", "text": "world"}
				]}
			]}
		}
	}`)

	if got.Description != "hello world" {
		t.Errorf("Description = %q, want %q", got.Description, "hello world")
	}
}

func TestADFHeadingsListsAndNesting(t *testing.T) {
	got := fetchFrom(t, "PROJ-1", `{
		"key": "PROJ-1",
		"fields": {
			"summary": "t",
			"description": {"type": "doc", "content": [
				{"type": "heading", "attrs": {"level": 2}, "content": [{"type": "text", "text": "Acceptance Criteria"}]},
				{"type": "orderedList", "attrs": {"order": 1}, "content": [
					{"type": "listItem", "content": [
						{"type": "paragraph", "content": [{"type": "text", "text": "All expired: listing hidden"}]}
					]},
					{"type": "listItem", "content": [
						{"type": "paragraph", "content": [{"type": "text", "text": "Some expired: listing stays visible"}]},
						{"type": "orderedList", "attrs": {"order": 1}, "content": [
							{"type": "listItem", "content": [
								{"type": "paragraph", "content": [{"type": "text", "text": "expired items rank last"}]}
							]}
						]}
					]},
					{"type": "listItem", "content": [
						{"type": "paragraph", "content": [{"type": "text", "text": "Configurable per region"}]}
					]}
				]},
				{"type": "paragraph", "content": [
					{"type": "text", "text": "Trusted: Vendor A"},
					{"type": "hardBreak"},
					{"type": "inlineCard", "attrs": {"url": "https://example.com/x"}}
				]},
				{"type": "bulletList", "content": [
					{"type": "listItem", "content": [
						{"type": "paragraph", "content": [{"type": "text", "text": "note one"}]}
					]}
				]}
			]}
		}
	}`)

	for _, want := range []string{
		"## Acceptance Criteria\n",
		"1. All expired: listing hidden\n",
		"2. Some expired: listing stays visible\n  1. expired items rank last\n3. Configurable per region",
		"Trusted: Vendor A\nhttps://example.com/x",
		"- note one",
	} {
		if !strings.Contains(got.Description, want) {
			t.Errorf("Description is missing %q\ngot:\n%s", want, got.Description)
		}
	}
	if strings.HasSuffix(got.Description, "\n") {
		t.Errorf("Description = %q, want no trailing newline", got.Description)
	}
}

func TestFetchTicketEpicAndLinkedIssues(t *testing.T) {
	got := fetchFrom(t, "PROJ-2", `{
		"key": "PROJ-2",
		"fields": {
			"summary": "Hide expired listings",
			"description": null,
			"parent": {"key": "PROJ-1", "fields": {"summary": "Checkout Improvements"}},
			"issuelinks": [
				{
					"type": {"inward": "is blocked by", "outward": "blocks"},
					"outwardIssue": {"key": "PROJ-3", "fields": {"summary": "Alert email"}}
				},
				{
					"type": {"inward": "is duplicated by", "outward": "duplicates"},
					"inwardIssue": {"key": "PROJ-4", "fields": {"summary": "Old ticket"}}
				}
			]
		}
	}`)

	if got.Epic != "PROJ-1: Checkout Improvements" {
		t.Errorf("Epic = %q", got.Epic)
	}
	want := []string{"blocks PROJ-3: Alert email", "is duplicated by PROJ-4: Old ticket"}
	if !slices.Equal(got.LinkedIssues, want) {
		t.Errorf("LinkedIssues = %q, want %q", got.LinkedIssues, want)
	}
	if got.Description != "" {
		t.Errorf("Description = %q, want empty", got.Description)
	}
}

func TestFetchTicketWithoutEpicOrLinks(t *testing.T) {
	got := fetchFrom(t, "PROJ-5", `{"key":"PROJ-5","fields":{"summary":"t","description":"d"}}`)

	if got.Epic != "" {
		t.Errorf("Epic = %q, want empty", got.Epic)
	}
	if len(got.LinkedIssues) != 0 {
		t.Errorf("LinkedIssues = %q, want none", got.LinkedIssues)
	}
}
