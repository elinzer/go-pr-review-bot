package digest

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/elinzer/go-pr-review-bot/internal/events"
	"github.com/elinzer/go-pr-review-bot/internal/models"
)

var chicago = mustLoad("America/Chicago")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func at(year int, month time.Month, day, hour, minute int) time.Time {
	return time.Date(year, month, day, hour, minute, 0, 0, chicago)
}

func checkBoundary(t *testing.T, now, want time.Time) {
	t.Helper()
	got := Boundary(now)
	if !got.Equal(want) {
		t.Errorf("Boundary(%v) = %v, want %v", now, got, want)
	}
	if got.Hour() != 9 {
		t.Errorf("Boundary(%v).Hour() = %d, want 9", now, got.Hour())
	}
}

func TestBoundary(t *testing.T) {
	tests := []struct {
		name      string
		now, want time.Time
	}{
		{"midweek", at(2026, 11, 18, 10, 0), at(2026, 11, 16, 9, 0)},
		{"exactly on it", at(2026, 11, 16, 9, 0), at(2026, 11, 16, 9, 0)},
		{"Monday before 9", at(2026, 11, 16, 8, 59), at(2026, 11, 9, 9, 0)},
		{"Sunday night", at(2026, 11, 22, 23, 0), at(2026, 11, 16, 9, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkBoundary(t, tt.now, tt.want)
		})
	}
}

func TestBoundaryAcrossDST(t *testing.T) {
	checkBoundary(t, at(2026, 11, 2, 12, 0), at(2026, 11, 2, 9, 0))
	checkBoundary(t, at(2026, 11, 2, 8, 30), at(2026, 10, 26, 9, 0))
}

func TestDue(t *testing.T) {
	now := at(2026, 11, 18, 10, 0)
	sent := func(periodEnd time.Time) []events.Event {
		return []events.Event{{Type: events.TypeDigestSent, PeriodEnd: periodEnd}}
	}

	tests := []struct {
		name string
		evts []events.Event
		want bool
	}{
		{"never sent", nil, true},
		{"already sent this week", sent(at(2026, 11, 16, 9, 0)), false},
		{"last sent a week ago", sent(at(2026, 11, 9, 9, 0)), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Due(tt.evts, now); got != tt.want {
				t.Errorf("Due = %v, want %v", got, tt.want)
			}
		})
	}
}

func checkCost(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) >= 1e-9 {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func TestComputeCostsAndCounts(t *testing.T) {
	since, until := at(2026, 11, 9, 9, 0), at(2026, 11, 16, 9, 0)
	inside := at(2026, 11, 12, 12, 0)
	opus := func(input, output int64) []models.Usage {
		return []models.Usage{{Model: "claude-opus-5-5", InputTokens: input, OutputTokens: output}}
	}

	evts := []events.Event{
		{Type: events.TypeBriefingCreated, TS: since, PRURL: "https://a", Usage: opus(100_000, 2_000)},
		{Type: events.TypeBriefingCreated, TS: inside, PRURL: "https://b", Usage: opus(10_000, 1_000), BudgetExhausted: true},
		{Type: events.TypeBriefingFailed, TS: inside, PRURL: "https://c", Usage: opus(50_000, 0)},
		{Type: events.TypeBriefingSkippedLarge, TS: inside, PRURL: "https://d"},
		{Type: events.TypeBriefingCreated, TS: inside, PRURL: "https://e", Usage: []models.Usage{{Model: "mystery-model", InputTokens: 1, OutputTokens: 1}}},
		{Type: events.TypeBriefingCreated, TS: until, PRURL: "https://f", Usage: opus(1_000_000, 0)},
	}

	got := Compute(evts, since, until)

	if !got.Since.Equal(since) || !got.Until.Equal(until) {
		t.Errorf("window = %v to %v, want %v to %v", got.Since, got.Until, since, until)
	}
	counts := []struct {
		name      string
		got, want int
	}{
		{"Briefed", got.Briefed, 3},
		{"SkippedLarge", got.SkippedLarge, 1},
		{"Failed", got.Failed, 1},
		{"BudgetExhausted", got.BudgetExhausted, 1},
		{"UnpricedCalls", got.UnpricedCalls, 1},
	}
	for _, c := range counts {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
	checkCost(t, "TotalCost", got.TotalCost, 0.70)
	checkCost(t, "MedianCost", got.MedianCost, 0.06)
	checkCost(t, "MaxCost", got.MaxCost, 0.44)
	if got.MaxCostPR != "https://a" {
		t.Errorf("MaxCostPR = %q, want https://a", got.MaxCostPR)
	}
}

func TestRender(t *testing.T) {
	s := Summary{
		Since:      at(2026, 11, 9, 9, 0),
		Until:      at(2026, 11, 16, 9, 0),
		Briefed:    3,
		TotalCost:  0.7,
		MedianCost: 0.06,
		MaxCost:    0.44,
		MaxCostPR:  "https://x",
	}

	got := Render(s, 0)
	for _, want := range []string{
		"*PR briefings: Nov 9 – Nov 16*",
		"Briefed: 3 · Too large: 0 · Failed: 0",
		"Cost: $0.70 total · $0.06 median · $0.44 max (<https://x|max PR>)",
		"Full-file budget ran out on 0 PRs",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q\ngot:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"unpriced", "unreadable"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q\ngot:\n%s", unwanted, got)
		}
	}

	if got := Render(s, 2); !strings.Contains(got, "2 unreadable log lines skipped") {
		t.Errorf("missing the unreadable line\ngot:\n%s", got)
	}
}
