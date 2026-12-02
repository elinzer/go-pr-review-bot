package budget

import (
	"slices"
	"strings"
	"testing"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

func TestSkipped(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"go.sum", true},
		{"web/package-lock.json", true},
		{"vendor/x/y.go", true},
		{"a/node_modules/b.js", true},
		{"app.min.js", true},
		{"dist/app.js.map", true},
		{"ui/__snapshots__/x.snap", true},
		{"api/v1/svc.pb.go", true},
		{"mock_gen.go", true},
		{"zz_generated.deepcopy.go", true},
		{"Generated/Foo.cs", true},
		{"main.go", false},
		{"vendored.go", false},
		{"docs/generator.md", false},
		{"maps.go", false},
		{"snapshot.go", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := Skipped(tt.path); got != tt.want {
				t.Errorf("Skipped(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestEligibleExcludesSkippedAndRemoved(t *testing.T) {
	pr := models.PRContext{Files: []models.FileChange{
		{Path: "a.go", Status: "modified"},
		{Path: "go.sum", Status: "modified"},
		{Path: "gone.go", Status: "removed"},
		{Path: "b.go", Status: "added"},
	}}

	got := Eligible(pr)
	want := []string{"a.go", "b.go"}
	if !slices.Equal(got, want) {
		t.Errorf("Eligible() = %v, want %v", got, want)
	}
}

func TestDiffTokensCountsPatchesAndOtherChanges(t *testing.T) {
	pr := models.PRContext{
		Files:        []models.FileChange{{Path: "a.go", Patch: strings.Repeat("x", 400)}},
		OtherChanges: []string{strings.Repeat("y", 40)},
	}

	if got := DiffTokens(pr); got != 110 {
		t.Errorf("DiffTokens() = %d, want 110", got)
	}
}

func TestSelectIncludesAllWhenUnderBudget(t *testing.T) {
	contents := map[string]string{
		"a.go": strings.Repeat("a", 40),
		"b.go": strings.Repeat("b", 80),
	}

	got := Select(0, contents, 1000)
	checkSelection(t, got, []string{"a.go", "b.go"}, nil, false)
}

func TestSelectDropsFilesOverLineCap(t *testing.T) {
	contents := map[string]string{
		"big.go":   strings.Repeat("x\n", MaxFileLines+1),
		"small.go": strings.Repeat("s", 10),
	}

	got := Select(0, contents, 1_000_000)
	checkSelection(t, got, []string{"small.go"}, []string{"big.go"}, false)
}

func TestSelectAllowsExactlyMaxLines(t *testing.T) {
	contents := map[string]string{"edge.go": strings.Repeat("x\n", MaxFileLines)}

	got := Select(0, contents, 1_000_000)
	checkSelection(t, got, []string{"edge.go"}, nil, false)
}

func TestSelectFillsSmallestFirstAndStopsAtBudget(t *testing.T) {
	contents := map[string]string{
		"a.go": strings.Repeat("a", 400),
		"b.go": strings.Repeat("b", 800),
		"c.go": strings.Repeat("c", 1200),
	}

	got := Select(50, contents, 400)
	checkSelection(t, got, []string{"a.go", "b.go"}, []string{"c.go"}, true)
}

func TestSelectDiffAlreadyOverBudget(t *testing.T) {
	contents := map[string]string{"a.go": "abcd"}

	got := Select(500, contents, 400)
	checkSelection(t, got, nil, []string{"a.go"}, true)
}

func checkSelection(t *testing.T, got Selection, wantFull, wantDiffOnly []string, wantExhausted bool) {
	t.Helper()
	if !slices.Equal(got.Full, wantFull) {
		t.Errorf("Full = %v, want %v", got.Full, wantFull)
	}
	if !slices.Equal(got.DiffOnly, wantDiffOnly) {
		t.Errorf("DiffOnly = %v, want %v", got.DiffOnly, wantDiffOnly)
	}
	if got.BudgetExhausted != wantExhausted {
		t.Errorf("BudgetExhausted = %v, want %v", got.BudgetExhausted, wantExhausted)
	}
}
