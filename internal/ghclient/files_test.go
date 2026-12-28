package ghclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

func TestGetPRContextPaginatesAndClassifies(t *testing.T) {
	var pages []string

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/pulls/7/files" {
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if got := r.URL.Query().Get("per_page"); got != "100" {
			t.Errorf("per_page = %q, want 100", got)
		}

		page := r.URL.Query().Get("page")
		pages = append(pages, page)

		var files []map[string]any
		switch page {
		case "1":
			for i := range 100 {
				files = append(files, map[string]any{
					"filename":  fmt.Sprintf("f%d.go", i),
					"status":    "modified",
					"patch":     "@@ -1 +1 @@\n+x",
					"additions": 1,
					"deletions": 0,
				})
			}
		case "2":
			files = []map[string]any{
				{"filename": "new.go", "previous_filename": "old.go", "status": "renamed", "patch": "@@ -1 +1 @@\n+y", "additions": 1, "deletions": 1},
				{"filename": "moved.go", "previous_filename": "was.go", "status": "renamed"},
				{"filename": "logo.png", "status": "added"},
			}
		default:
			t.Errorf("unexpected page %q", page)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(files)
	})

	summary := models.PullRequestSummary{RepoFullName: "o/r", Number: 7}
	got, err := c.GetPRContext(context.Background(), summary)
	if err != nil {
		t.Fatalf("GetPRContext() returned error: %v", err)
	}

	if got.Summary != summary {
		t.Errorf("Summary = %+v, want %+v", got.Summary, summary)
	}
	if len(got.Files) != 101 {
		t.Fatalf("len(Files) = %d, want 101", len(got.Files))
	}
	if f := got.Files[0]; f.PreviousPath != "" {
		t.Errorf("Files[0].PreviousPath = %q, want empty for a modified file", f.PreviousPath)
	}
	if f := got.Files[100]; f.Path != "new.go" || f.PreviousPath != "old.go" || f.Status != "renamed" {
		t.Errorf("Files[100] = %+v, want new.go renamed from old.go", f)
	}

	wantOther := []string{
		"renamed: was.go -> moved.go (no content change)",
		"added: logo.png (no diff shown: binary or too large)",
	}
	if !slices.Equal(got.OtherChanges, wantOther) {
		t.Errorf("OtherChanges = %q\nwant %q", got.OtherChanges, wantOther)
	}
	if !slices.Equal(pages, []string{"1", "2"}) {
		t.Errorf("pages requested = %v, want [1 2]", pages)
	}
}

func TestGetFileContentSendsRawAcceptAndRef(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "application/vnd.github.raw+json" {
			t.Errorf("Accept = %q, want application/vnd.github.raw+json", got)
		}
		if got := r.URL.Query().Get("ref"); got != "abc123" {
			t.Errorf("ref = %q, want abc123", got)
		}
		if r.URL.Path != "/repos/o/r/contents/pkg/a.go" {
			t.Errorf("path = %q, want /repos/o/r/contents/pkg/a.go", r.URL.Path)
		}
		w.Write([]byte("package a\n"))
	})

	got, err := c.GetFileContent(context.Background(), "o/r", "pkg/a.go", "abc123")
	if err != nil {
		t.Fatalf("GetFileContent() returned error: %v", err)
	}
	if got != "package a\n" {
		t.Errorf("GetFileContent() = %q, want %q", got, "package a\n")
	}
}

func TestGetFileContentEscapesPath(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		want := "/repos/o/r/contents/docs/my%20file%231.md"
		if got := r.URL.EscapedPath(); got != want {
			t.Errorf("escaped path = %q, want %q", got, want)
		}
		w.Write([]byte("ok"))
	})

	if _, err := c.GetFileContent(context.Background(), "o/r", "docs/my file#1.md", "sha"); err != nil {
		t.Fatalf("GetFileContent() returned error: %v", err)
	}
}

func TestGetFileContentReturnsAPIErrorOn404(t *testing.T) {
	var calls atomic.Int32

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})

	_, err := c.GetFileContent(context.Background(), "o/r", "gone.go", "sha")
	if err == nil {
		t.Fatal("GetFileContent() returned nil error on 404")
	}

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error %v is not an *APIError", err)
	}
	if apiErr.StatusCode != http.StatusNotFound {
		t.Errorf("StatusCode = %d, want 404", apiErr.StatusCode)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("server saw %d requests, want 2 (404 is retried once)", n)
	}
}
