package budget

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

const (
	TokenBudget  = 150_000
	MaxFileLines = 2000
)

type Selection struct {
	Full            []string
	DiffOnly        []string
	BudgetExhausted bool
}

type candidate struct {
	path   string
	tokens int
}

func EstimateTokens(s string) int {
	return (len(s) + 3) / 4
}

var skippedSuffixes = []string{".min.js", ".min.css", ".map", ".snap", ".pb.go", "_gen.go"}

func Skipped(p string) bool {
	switch path.Base(p) {
	case "go.sum", "package-lock.json", "yarn.lock", "pnpm-lock.yaml",
		"poetry.lock", "Pipfile.lock", "Cargo.lock", "Gemfile.lock":
		return true
	}

	for _, suffix := range skippedSuffixes {
		if strings.HasSuffix(p, suffix) {
			return true
		}
	}

	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "vendor", "node_modules", "__snapshots__":
			return true
		}
		if strings.Contains(strings.ToLower(seg), "generated") {
			return true
		}
	}

	return false
}

func DiffTokens(pr models.PRContext) int {
	total := 0
	for _, f := range pr.Files {
		total += EstimateTokens(f.Patch)
	}
	for _, line := range pr.OtherChanges {
		total += EstimateTokens(line)
	}
	return total
}

func Eligible(pr models.PRContext) []string {
	eligible := []string{}
	for _, f := range pr.Files {
		if !Skipped(f.Path) && f.Status != "removed" {
			eligible = append(eligible, f.Path)
		}
	}
	return eligible
}

func Select(diffTokens int, contents map[string]string, budget int) Selection {
	var sel Selection
	remaining := budget - diffTokens

	var candidates []candidate
	for p, content := range contents {
		if lineCount(content) > MaxFileLines {
			sel.DiffOnly = append(sel.DiffOnly, p)
			continue
		}
		candidates = append(candidates, candidate{path: p, tokens: EstimateTokens(content)})
	}

	slices.SortFunc(candidates, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(a.tokens, b.tokens), strings.Compare(a.path, b.path))
	})

	for _, c := range candidates {
		if sel.BudgetExhausted || c.tokens > remaining {
			sel.DiffOnly = append(sel.DiffOnly, c.path)
			sel.BudgetExhausted = true
			continue
		}
		sel.Full = append(sel.Full, c.path)
		remaining -= c.tokens
	}

	slices.Sort(sel.Full)
	slices.Sort(sel.DiffOnly)
	return sel
}

func lineCount(s string) int {
	n := strings.Count(s, "\n")
	if s != "" && !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}
