package poller

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/elinzer/go-pr-review-bot/internal/budget"
	"github.com/elinzer/go-pr-review-bot/internal/models"
)

type fakeGitHub struct {
	prs          []models.PullRequestSummary
	ctxs         map[string]models.PRContext
	ctxErr       map[string]error
	contents     map[string]string
	contentErr   map[string]error
	contentPaths []string
}

func (f *fakeGitHub) ListTeamReviewRequests(ctx context.Context) ([]models.PullRequestSummary, error) {
	return f.prs, nil
}

func (f *fakeGitHub) GetPRContext(ctx context.Context, summary models.PullRequestSummary) (models.PRContext, error) {
	if err := f.ctxErr[summary.URL]; err != nil {
		return models.PRContext{}, err
	}
	pr := f.ctxs[summary.URL]
	pr.Summary = summary
	pr.Files = slices.Clone(pr.Files)
	return pr, nil
}

func (f *fakeGitHub) GetFileContent(ctx context.Context, repo, path, ref string) (string, error) {
	f.contentPaths = append(f.contentPaths, path)
	return f.contents[path], f.contentErr[path]
}

type fakeJira struct {
	tickets map[string]*models.JiraContext
	err     error
}

func (f *fakeJira) FetchTicket(ctx context.Context, key string) (*models.JiraContext, error) {
	if f.err != nil {
		return nil, f.err
	}
	if ticket, ok := f.tickets[key]; ok {
		return ticket, nil
	}
	return nil, errors.New("no such ticket: " + key)
}

type fakeModel struct {
	briefing models.Briefing
	usage    []models.Usage
	err      error
	calls    int
	lastPR   models.PRContext
}

func (f *fakeModel) Brief(ctx context.Context, pr models.PRContext, jira *models.JiraContext, jiraKey string) (models.Briefing, []models.Usage, error) {
	f.calls++
	f.lastPR = pr
	return f.briefing, f.usage, f.err
}

func summary(number int, branch string) models.PullRequestSummary {
	url := "https://github.com/o/r/pull/" + string(rune('0'+number))
	return models.PullRequestSummary{
		URL:          url,
		RepoFullName: "o/r",
		Number:       number,
		Title:        "Fix paging",
		HeadSHA:      "abc123",
		Branch:       branch,
	}
}

func changed(paths ...string) models.PRContext {
	var pr models.PRContext
	for _, p := range paths {
		pr.Files = append(pr.Files, models.FileChange{Path: p, Status: "modified", Additions: 1, Patch: "@@ -1 +1 @@\n+x"})
	}
	return pr
}

func TestPrepareMarksFullAndDiffOnlyFiles(t *testing.T) {
	pr := summary(1, "main")
	small := strings.Repeat("x", 100)
	gh := &fakeGitHub{
		ctxs:     map[string]models.PRContext{pr.URL: changed("small.go", "huge.go", "go.sum")},
		contents: map[string]string{"small.go": small, "huge.go": strings.Repeat("x\n", 2500)},
	}
	model := &fakeModel{usage: []models.Usage{{Model: "claude-opus-5-5", InputTokens: 7}}}
	p := &Pipeline{GitHub: gh, Jira: &fakeJira{}, Model: model, Budget: budget.TokenBudget}

	got, err := p.Prepare(context.Background(), pr)
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}

	if want := []string{"small.go"}; !slices.Equal(got.FullFiles, want) {
		t.Errorf("FullFiles = %v, want %v", got.FullFiles, want)
	}
	if want := []string{"huge.go"}; !slices.Equal(got.DiffOnlyFiles, want) {
		t.Errorf("DiffOnlyFiles = %v, want %v", got.DiffOnlyFiles, want)
	}
	if want := []string{"huge.go"}; !slices.Equal(got.Briefing.DiffOnlyFiles, want) {
		t.Errorf("Briefing.DiffOnlyFiles = %v, want %v", got.Briefing.DiffOnlyFiles, want)
	}
	if got.Briefing.FileCount != 3 || got.Briefing.Additions != 3 {
		t.Errorf("FileCount, Additions = %d, %d, want 3, 3", got.Briefing.FileCount, got.Briefing.Additions)
	}
	if !slices.Equal(got.Usage, model.usage) {
		t.Errorf("Usage = %v, want %v", got.Usage, model.usage)
	}

	if len(model.lastPR.Files) != 3 {
		t.Fatalf("model saw %d files, want 3", len(model.lastPR.Files))
	}
	for _, f := range model.lastPR.Files {
		want := ""
		if f.Path == "small.go" {
			want = small
		}
		if f.FullContent != want {
			t.Errorf("model saw %d bytes of full content for %s, want %d", len(f.FullContent), f.Path, len(want))
		}
	}
	if slices.Contains(gh.contentPaths, "go.sum") {
		t.Error("fetched go.sum, want it skipped")
	}
}

func TestPrepareContentFetchFailureIsDiffOnly(t *testing.T) {
	pr := summary(1, "main")
	gh := &fakeGitHub{
		ctxs:       map[string]models.PRContext{pr.URL: changed("a.go", "b.go")},
		contents:   map[string]string{"b.go": "package b\n"},
		contentErr: map[string]error{"a.go": errors.New("boom")},
	}
	model := &fakeModel{}
	p := &Pipeline{GitHub: gh, Jira: &fakeJira{}, Model: model, Budget: budget.TokenBudget}

	got, err := p.Prepare(context.Background(), pr)
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if want := []string{"a.go"}; !slices.Equal(got.DiffOnlyFiles, want) {
		t.Errorf("DiffOnlyFiles = %v, want %v", got.DiffOnlyFiles, want)
	}
	if want := []string{"b.go"}; !slices.Equal(got.FullFiles, want) {
		t.Errorf("FullFiles = %v, want %v", got.FullFiles, want)
	}
	if model.calls != 1 {
		t.Errorf("model calls = %d, want 1", model.calls)
	}
}

func tooLargeContext() models.PRContext {
	return models.PRContext{Files: []models.FileChange{
		{Path: "big.go", Status: "modified", Additions: 1, Patch: strings.Repeat("x", 4*150_001)},
	}}
}

func TestPrepareTooLargeSkipsModelAndFetches(t *testing.T) {
	pr := summary(1, "ABC-1-big")
	gh := &fakeGitHub{ctxs: map[string]models.PRContext{pr.URL: tooLargeContext()}}
	jira := &fakeJira{tickets: map[string]*models.JiraContext{"ABC-1": {Key: "ABC-1", Title: "Big"}}}
	model := &fakeModel{}
	p := &Pipeline{GitHub: gh, Jira: jira, Model: model, Budget: budget.TokenBudget}

	got, err := p.Prepare(context.Background(), pr)
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if got.Kind != KindTooLarge {
		t.Errorf("Kind = %v, want KindTooLarge", got.Kind)
	}
	if got.TooLarge.PR.URL != pr.URL || got.TooLarge.JiraKey != "ABC-1" || got.TooLarge.JiraTitle != "Big" {
		t.Errorf("TooLarge = %+v, want the PR, ABC-1 and Big", got.TooLarge)
	}
	if got.EstimatedTokens <= 150_000 || got.TooLarge.EstimatedTokens != got.EstimatedTokens {
		t.Errorf("EstimatedTokens = %d and %d, want both the same and over 150000", got.EstimatedTokens, got.TooLarge.EstimatedTokens)
	}
	if model.calls != 0 || len(gh.contentPaths) != 0 {
		t.Errorf("model calls = %d, content fetches = %v, want none", model.calls, gh.contentPaths)
	}
}

func TestPrepareJiraFailureStillBriefs(t *testing.T) {
	pr := summary(1, "ABC-1-x")
	gh := &fakeGitHub{ctxs: map[string]models.PRContext{pr.URL: changed("a.go")}}
	model := &fakeModel{briefing: models.Briefing{PRSummary: "Adds x."}}
	p := &Pipeline{GitHub: gh, Jira: &fakeJira{err: errors.New("jira down")}, Model: model, Budget: budget.TokenBudget}

	got, err := p.Prepare(context.Background(), pr)
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if got.Kind != KindBriefing {
		t.Errorf("Kind = %v, want KindBriefing", got.Kind)
	}
	if got.Briefing.JiraKey != "ABC-1" || got.Briefing.JiraFetched {
		t.Errorf("JiraKey, JiraFetched = %q, %v, want ABC-1, false", got.Briefing.JiraKey, got.Briefing.JiraFetched)
	}
	if got.Briefing.Briefing.PRSummary != "Adds x." {
		t.Errorf("PRSummary = %q, want %q", got.Briefing.Briefing.PRSummary, "Adds x.")
	}
}
