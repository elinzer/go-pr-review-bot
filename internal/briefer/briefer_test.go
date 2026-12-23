package briefer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/elinzer/go-pr-review-bot/internal/models"
	"github.com/elinzer/go-pr-review-bot/internal/prompt"
)

type fakeClient struct {
	text   string
	usage  models.Usage
	err    error
	system string
	user   string
}

func (f *fakeClient) CreateMessage(ctx context.Context, system, user string, schema map[string]any) (string, models.Usage, error) {
	f.system, f.user = system, user
	return f.text, f.usage, f.err
}

var (
	testPR = models.PRContext{
		Files: []models.FileChange{{Path: "a.go", Status: "modified", Additions: 1, Patch: "@@ -1 +1 @@\n+x"}},
	}
	testTicket = &models.JiraContext{Key: "ABC-1", Title: "Add thing"}
)

func encode(t *testing.T, b models.Briefing) string {
	t.Helper()
	encoded, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("encoding briefing: %v", err)
	}
	return string(encoded)
}

func briefWith(t *testing.T, response models.Briefing, jira *models.JiraContext) models.Briefing {
	t.Helper()
	b := &Briefer{Client: &fakeClient{text: encode(t, response)}}
	got, _, err := b.Brief(context.Background(), testPR, jira, "")
	if err != nil {
		t.Fatalf("Brief error: %v", err)
	}
	return got
}

func TestBriefReturnsParsedBriefingAndUsage(t *testing.T) {
	usage := models.Usage{Model: "claude-opus-5-5", InputTokens: 1000, OutputTokens: 200}
	f := &fakeClient{text: encode(t, models.Briefing{PRSummary: "Adds x."}), usage: usage}

	got, gotUsage, err := (&Briefer{Client: f}).Brief(context.Background(), testPR, nil, "")
	if err != nil {
		t.Fatalf("Brief error: %v", err)
	}
	if got.PRSummary != "Adds x." {
		t.Errorf("PRSummary = %q, want %q", got.PRSummary, "Adds x.")
	}
	if want := []models.Usage{usage}; !slices.Equal(gotUsage, want) {
		t.Errorf("usage = %+v, want %+v", gotUsage, want)
	}
	if f.system != prompt.System {
		t.Errorf("system prompt = %q, want prompt.System", f.system)
	}
	if !strings.Contains(f.user, "=== FILE: a.go") {
		t.Errorf("user message is missing a.go:\n%s", f.user)
	}
}

func TestBriefDropsLookItemsForUnknownFiles(t *testing.T) {
	got := briefWith(t, models.Briefing{
		PRSummary: "Adds x.",
		WhereToLook: []models.LookItem{
			{File: "a.go", Line: 10, Why: "first"},
			{File: "nope.go", Line: 5, Why: "unknown file"},
			{File: "a.go", Line: -3, Why: "second"},
		},
	}, nil)

	want := []models.LookItem{
		{File: "a.go", Line: 10, Why: "first"},
		{File: "a.go", Line: 0, Why: "second"},
	}
	if !slices.Equal(got.WhereToLook, want) {
		t.Errorf("WhereToLook = %+v, want %+v", got.WhereToLook, want)
	}
}

func TestBriefCapsLookItemsAtSix(t *testing.T) {
	var items []models.LookItem
	for i := range 9 {
		items = append(items, models.LookItem{File: "a.go", Line: i + 1, Why: fmt.Sprintf("item %d", i)})
	}

	got := briefWith(t, models.Briefing{PRSummary: "Adds x.", WhereToLook: items}, nil)

	if !slices.Equal(got.WhereToLook, items[:6]) {
		t.Errorf("WhereToLook = %+v, want the first six items", got.WhereToLook)
	}
}

func TestBriefDropsInvalidAlignment(t *testing.T) {
	got := briefWith(t, models.Briefing{
		PRSummary: "Adds x.",
		TicketAlignment: []models.Alignment{
			{Status: "met", Note: "one"},
			{Status: "done", Note: "two"},
			{Status: "gap", Note: "three"},
		},
	}, testTicket)

	want := []models.Alignment{
		{Status: models.AlignmentMet, Note: "one"},
		{Status: models.AlignmentGap, Note: "three"},
	}
	if !slices.Equal(got.TicketAlignment, want) {
		t.Errorf("TicketAlignment = %+v, want %+v", got.TicketAlignment, want)
	}
}

func TestBriefClearsTicketFieldsWithoutJira(t *testing.T) {
	got := briefWith(t, models.Briefing{
		TicketSummary:   "x",
		PRSummary:       "Adds x.",
		TicketAlignment: []models.Alignment{{Status: "met", Note: "one"}},
	}, nil)

	if got.PRSummary != "Adds x." {
		t.Errorf("PRSummary = %q, want %q", got.PRSummary, "Adds x.")
	}
	if got.TicketSummary != "" {
		t.Errorf("TicketSummary = %q, want empty", got.TicketSummary)
	}
	if got.TicketAlignment != nil {
		t.Errorf("TicketAlignment = %+v, want nil", got.TicketAlignment)
	}
}

func TestBriefWrapsCallErrorWithUsage(t *testing.T) {
	f := &fakeClient{
		err:   errors.New("refused: cyber"),
		usage: models.Usage{Model: "claude-opus-5-5", InputTokens: 500},
	}

	_, _, err := (&Briefer{Client: f}).Brief(context.Background(), testPR, nil, "")

	var be *Error
	if !errors.As(err, &be) {
		t.Fatalf("error = %v, want a *briefer.Error", err)
	}
	if be.Reason != "model call failed" {
		t.Errorf("Reason = %q, want %q", be.Reason, "model call failed")
	}
	if len(be.Usage) != 1 || be.Usage[0].InputTokens != 500 {
		t.Errorf("Usage = %+v, want one entry with 500 input tokens", be.Usage)
	}
	if !errors.Is(err, f.err) {
		t.Error("errors.Is cannot find the original error; check Unwrap")
	}
	if want := "model call failed: refused: cyber"; err.Error() != want {
		t.Errorf("Error() = %q, want %q", err.Error(), want)
	}
}

func TestBriefRejectsUnparseableAndEmpty(t *testing.T) {
	tests := []struct {
		name, text, reason string
	}{
		{"unparseable", "not json", "unparseable briefing"},
		{"empty", `{"pr_summary":"  "}`, "empty briefing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &Briefer{Client: &fakeClient{text: tt.text}}
			_, _, err := b.Brief(context.Background(), testPR, nil, "")

			var be *Error
			if !errors.As(err, &be) {
				t.Fatalf("error = %v, want a *briefer.Error", err)
			}
			if be.Reason != tt.reason {
				t.Errorf("Reason = %q, want %q", be.Reason, tt.reason)
			}
		})
	}
}
