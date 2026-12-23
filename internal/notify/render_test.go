package notify

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

func sampleMessage() BriefingMessage {
	return BriefingMessage{
		PR: models.PullRequestSummary{
			URL:          "https://github.com/o/r/pull/7",
			RepoFullName: "o/r",
			Number:       7,
			Title:        "Fix paging",
		},
		JiraKey:     "ABC-1",
		JiraFetched: true,
		FileCount:   2,
		Additions:   10,
		Deletions:   3,
		Briefing: models.Briefing{
			TicketSummary: "Fix last page.",
			PRSummary:     "Uses ceil.",
			TicketAlignment: []models.Alignment{
				{Status: models.AlignmentMet, Note: "Fixes bug"},
				{Status: models.AlignmentGap, Note: "has_next untouched"},
			},
			WhereToLook: []models.LookItem{
				{File: "pager.go", Line: 41, Why: "total=0"},
				{File: "pager_test.go", Line: 0, Why: "no empty case"},
			},
		},
	}
}

func checkContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q\ngot:\n%s", want, got)
		}
	}
}

func checkOmits(t *testing.T, got string, unwanted ...string) {
	t.Helper()
	for _, s := range unwanted {
		if strings.Contains(got, s) {
			t.Errorf("unexpected %q\ngot:\n%s", s, got)
		}
	}
}

func TestRenderBriefingTextLayout(t *testing.T) {
	got := RenderBriefingText(sampleMessage())

	checkContains(t, got,
		":clipboard: *<https://github.com/o/r/pull/7|o/r#7 — Fix paging>*\nABC-1 · 2 files · +10 −3\n\n",
		"*What the ticket asks for*\nFix last page.\n\n",
		"*What the PR does*\nUses ceil.\n\n",
		"*Ticket vs PR*\n:white_check_mark: Fixes bug\n:warning: has_next untouched\n\n",
		"*Where to look*\n• `pager.go:41` — total=0\n• `pager_test.go` — no empty case",
	)
	checkOmits(t, got, "Diff only")
}

func TestRenderBriefingTextNoTicket(t *testing.T) {
	m := sampleMessage()
	m.JiraKey = ""
	m.JiraFetched = false

	got := RenderBriefingText(m)

	checkContains(t, got, "No linked Jira ticket found.", "no ticket ·")
	checkOmits(t, got, "*Ticket vs PR*")
}

func TestRenderBriefingTextTicketFetchFailed(t *testing.T) {
	m := sampleMessage()
	m.JiraFetched = false

	got := RenderBriefingText(m)

	checkContains(t, got, "ABC-1 couldn't be fetched.")
	checkOmits(t, got, "*Ticket vs PR*")
}

func TestRenderBriefingTextDiffOnlyFooter(t *testing.T) {
	m := sampleMessage()
	m.DiffOnlyFiles = []string{"a.go", "b.go"}

	checkContains(t, RenderBriefingText(m), "_Diff only (size limits): a.go, b.go_")
}

func TestRenderEscapesSlackControlCharacters(t *testing.T) {
	m := sampleMessage()
	m.PR.Title = "Use List<T> & friends"
	m.Briefing.PRSummary = "if a && b < c"
	m.Briefing.WhereToLook[0].Why = "returns <nil>"

	checkContains(t, RenderBriefingText(m),
		"List&lt;T&gt; &amp; friends",
		"a &amp;&amp; b &lt; c",
		"&lt;nil&gt;",
		"<https://github.com/o/r/pull/7|",
	)
}

func TestBriefingBlocksTruncateLongSections(t *testing.T) {
	for _, char := range []string{"x", "é"} {
		t.Run(char, func(t *testing.T) {
			m := sampleMessage()
			m.Briefing.PRSummary = strings.Repeat(char, 5000)

			var summary string
			for _, b := range briefingBlocks(m) {
				if n := utf8.RuneCountInString(b.Text.Text); n > 3000 {
					t.Errorf("block has %d characters, want at most 3000", n)
				}
				if strings.HasPrefix(b.Text.Text, "*What the PR does*") {
					summary = b.Text.Text
				}
			}

			if n := utf8.RuneCountInString(summary); n != 3000 {
				t.Errorf("PR summary block has %d characters, want exactly 3000", n)
			}
			if !strings.HasSuffix(summary, "…") {
				t.Error("PR summary block does not end with …")
			}
			if !utf8.ValidString(summary) {
				t.Error("PR summary block was cut in the middle of a character")
			}
		})
	}
}

func TestRenderTooLargeText(t *testing.T) {
	got := RenderTooLargeText(TooLargeMessage{
		PR:              sampleMessage().PR,
		JiraKey:         "ABC-1",
		JiraTitle:       "Big migration",
		FileCount:       84,
		Additions:       6200,
		Deletions:       3100,
		EstimatedTokens: 210000,
	})

	checkContains(t, got,
		":clipboard: *<https://github.com/o/r/pull/7|o/r#7 — Fix paging>*",
		"ABC-1: Big migration",
		"Too large to brief (84 files, +6200 −3100, ~210000 tokens of diff). Review without a head start.",
	)
}
