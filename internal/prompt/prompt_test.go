package prompt

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

func checkContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q\ngot:\n%s", want, got)
		}
	}
}

func TestSystemPromptEmbedded(t *testing.T) {
	checkContains(t, System, "Give them a head start", "[diff only]")
}

func TestBuildUserLabelsFullAndDiffOnlyFiles(t *testing.T) {
	pr := models.PRContext{
		Summary: models.PullRequestSummary{
			RepoFullName: "o/r",
			Title:        "Add A",
			Branch:       "el/add-a",
			Body:         "Adds A.",
		},
		Files: []models.FileChange{
			{Path: "a.go", Additions: 1, Patch: "@@ -1 +1 @@\n+func A() {}", FullContent: "package a\nfunc A() {}\n"},
			{Path: "b.go", Additions: 1, Patch: "@@ -1 +1 @@\n+func B() {}"},
		},
	}

	got := BuildUser(pr, nil, "")

	checkContains(t, got,
		"# Pull request\n\nRepo: o/r\nTitle: Add A\nBranch: el/add-a\n",
		"## PR body\nAdds A.\n",
		"=== FILE: a.go (+1 -0) [full file + diff] ===\n--- full file at PR head ---\npackage a",
		"func A() {}\n--- diff ---\n@@ -1 +1 @@",
		"=== FILE: b.go (+1 -0) [diff only] ===\n@@ -1 +1 @@",
	)
	if strings.Contains(got, "## Files changed without a diff") {
		t.Errorf("unexpected other-changes section\ngot:\n%s", got)
	}
}

func TestBuildUserRenamedAndOtherChanges(t *testing.T) {
	pr := models.PRContext{
		Files: []models.FileChange{
			{Path: "new.go", PreviousPath: "old.go", Additions: 2, Deletions: 1, Patch: "@@ -1 +1 @@\n+x"},
		},
		OtherChanges: []string{"added: logo.png (no diff shown: binary or too large)"},
	}

	checkContains(t, BuildUser(pr, nil, ""),
		"=== FILE: new.go (renamed from old.go) (+2 -1) [diff only] ===",
		"## Files changed without a diff\n- added: logo.png (no diff shown: binary or too large)\n",
	)
}

func TestBuildUserJiraVariants(t *testing.T) {
	ticket := &models.JiraContext{
		Key:          "ABC-1",
		Title:        "Add thing",
		Description:  "Do the thing.",
		Epic:         "ABC-0: Parent",
		LinkedIssues: []string{"blocks ABC-2: Other"},
	}

	tests := []struct {
		name  string
		jira  *models.JiraContext
		key   string
		wants []string
	}{
		{"full ticket", ticket, "ABC-1", []string{
			"Jira ticket: ABC-1\nTitle: Add thing\nEpic: ABC-0: Parent\nDescription:\nDo the thing.\n",
			"Linked issues:\n- blocks ABC-2: Other\n",
		}},
		{"bare ticket", &models.JiraContext{Key: "ABC-1", Title: "Add thing"}, "ABC-1", []string{
			"Jira ticket: ABC-1\nTitle: Add thing\nDescription:\n(empty)\n",
		}},
		{"fetch failed", nil, "ABC-1", []string{"Ticket ABC-1 is referenced but could not be fetched."}},
		{"no ticket", nil, "", []string{"No linked Jira ticket found."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkContains(t, BuildUser(models.PRContext{}, tt.jira, tt.key), tt.wants...)
		})
	}
}

func TestBuildUserEmptyBody(t *testing.T) {
	checkContains(t, BuildUser(models.PRContext{}, nil, ""), "## PR body\n(empty)")
}

type schemaNode struct {
	Type                 string                `json:"type"`
	Properties           map[string]schemaNode `json:"properties"`
	Required             []string              `json:"required"`
	AdditionalProperties *bool                 `json:"additionalProperties"`
	Items                *schemaNode           `json:"items"`
	Enum                 []string              `json:"enum"`
}

func checkStrictObject(t *testing.T, name string, node *schemaNode, wantRequired ...string) {
	t.Helper()
	if node == nil {
		t.Fatalf("%s: schema is missing", name)
	}
	if node.Type != "object" {
		t.Errorf("%s: type = %q, want object", name, node.Type)
	}
	if node.AdditionalProperties == nil || *node.AdditionalProperties {
		t.Errorf("%s: additionalProperties must be false", name)
	}
	slices.Sort(wantRequired)
	if got := slices.Sorted(slices.Values(node.Required)); !slices.Equal(got, wantRequired) {
		t.Errorf("%s: required = %v, want %v", name, got, wantRequired)
	}
	if len(node.Properties) != len(wantRequired) {
		t.Errorf("%s: has %d properties, want %d", name, len(node.Properties), len(wantRequired))
	}
}

func TestSchemaShape(t *testing.T) {
	encoded, err := json.Marshal(Schema())
	if err != nil {
		t.Fatalf("marshaling schema: %v", err)
	}
	var root schemaNode
	if err := json.Unmarshal(encoded, &root); err != nil {
		t.Fatalf("decoding schema: %v", err)
	}

	checkStrictObject(t, "root", &root, "ticket_summary", "pr_summary", "ticket_alignment", "where_to_look")

	alignment := root.Properties["ticket_alignment"].Items
	checkStrictObject(t, "ticket_alignment item", alignment, "status", "note")
	if got, want := alignment.Properties["status"].Enum, []string{"met", "gap", "extra", "unclear"}; !slices.Equal(got, want) {
		t.Errorf("status enum = %v, want %v", got, want)
	}

	look := root.Properties["where_to_look"].Items
	checkStrictObject(t, "where_to_look item", look, "file", "line", "why")
	if got := look.Properties["line"].Type; got != "integer" {
		t.Errorf("line type = %q, want integer", got)
	}
}
