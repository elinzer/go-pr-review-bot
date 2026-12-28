package prompt

import (
	"cmp"
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

//go:embed briefing_system.md
var System string

func BuildUser(pr models.PRContext, jira *models.JiraContext, jiraKey string) string {
	var b strings.Builder

	b.WriteString("# Pull request\n\n")
	fmt.Fprintf(&b, "Repo: %s\n", pr.Summary.RepoFullName)
	fmt.Fprintf(&b, "Title: %s\n", pr.Summary.Title)
	fmt.Fprintf(&b, "Branch: %s\n", pr.Summary.Branch)
	fmt.Fprintf(&b, "\n## PR body\n%s\n", orEmpty(pr.Summary.Body))

	b.WriteString("\n## Jira context\n")
	writeJira(&b, jira, jiraKey)

	b.WriteString("\n## Files\n")
	for _, f := range pr.Files {
		writeFile(&b, f)
	}

	if len(pr.OtherChanges) > 0 {
		b.WriteString("## Files changed without a diff\n")
		writeBullets(&b, pr.OtherChanges)
	}

	return b.String()
}

func writeJira(b *strings.Builder, jira *models.JiraContext, jiraKey string) {
	switch {
	case jira != nil:
		fmt.Fprintf(b, "Jira ticket: %s\nTitle: %s\n", jira.Key, jira.Title)
		if jira.Epic != "" {
			fmt.Fprintf(b, "Epic: %s\n", jira.Epic)
		}
		fmt.Fprintf(b, "Description:\n%s\n", orEmpty(jira.Description))
		if len(jira.LinkedIssues) > 0 {
			b.WriteString("\nLinked issues:\n")
			writeBullets(b, jira.LinkedIssues)
		}
	case jiraKey != "":
		fmt.Fprintf(b, "Ticket %s is referenced but could not be fetched.\n", jiraKey)
	default:
		b.WriteString("No linked Jira ticket found.\n")
	}
}

func writeFile(b *strings.Builder, f models.FileChange) {
	fmt.Fprintf(b, "=== FILE: %s", f.Path)
	if f.PreviousPath != "" {
		fmt.Fprintf(b, " (renamed from %s)", f.PreviousPath)
	}
	fmt.Fprintf(b, " (+%d -%d)", f.Additions, f.Deletions)

	if f.FullContent != "" {
		b.WriteString(" [full file + diff] ===\n--- full file at PR head ---\n")
		b.WriteString(strings.TrimSuffix(f.FullContent, "\n"))
		b.WriteString("\n--- diff ---\n")
	} else {
		b.WriteString(" [diff only] ===\n")
	}
	fmt.Fprintf(b, "%s\n\n", f.Patch)
}

func writeBullets(b *strings.Builder, lines []string) {
	for _, line := range lines {
		fmt.Fprintf(b, "- %s\n", line)
	}
}

func orEmpty(s string) string {
	return cmp.Or(strings.TrimSpace(s), "(empty)")
}

func Schema() map[string]any {
	return object(map[string]any{
		"ticket_summary": typed("string"),
		"pr_summary":     typed("string"),
		"ticket_alignment": array(object(map[string]any{
			"status": map[string]any{
				"type": "string",
				"enum": []models.AlignmentStatus{
					models.AlignmentMet,
					models.AlignmentGap,
					models.AlignmentExtra,
					models.AlignmentUnclear,
				},
			},
			"note": typed("string"),
		})),
		"where_to_look": array(object(map[string]any{
			"file": typed("string"),
			"line": typed("integer"),
			"why":  typed("string"),
		})),
	})
}

func typed(name string) map[string]any {
	return map[string]any{"type": name}
}

func array(items map[string]any) map[string]any {
	return map[string]any{"type": "array", "items": items}
}

func object(properties map[string]any) map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           properties,
		"required":             slices.Sorted(maps.Keys(properties)),
		"additionalProperties": false,
	}
}
