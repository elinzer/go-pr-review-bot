package notify

import (
	"fmt"
	"strings"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

const maxSectionChars = 3000

type BriefingMessage struct {
	PR            models.PullRequestSummary
	JiraKey       string
	JiraFetched   bool
	FileCount     int
	Additions     int
	Deletions     int
	Briefing      models.Briefing
	DiffOnlyFiles []string
}

type TooLargeMessage struct {
	PR              models.PullRequestSummary
	JiraKey         string
	JiraTitle       string
	FileCount       int
	Additions       int
	Deletions       int
	EstimatedTokens int
}

type block struct {
	Type string    `json:"type"`
	Text blockText `json:"text"`
}

type blockText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func RenderBriefingText(m BriefingMessage) string {
	return strings.Join(briefingSections(m), "\n\n")
}

func RenderTooLargeText(m TooLargeMessage) string {
	lines := []string{header(m.PR)}
	if m.JiraTitle != "" {
		lines = append(lines, fmt.Sprintf("%s: %s", m.JiraKey, esc(m.JiraTitle)))
	}
	lines = append(lines, fmt.Sprintf(
		"Too large to brief (%d files, +%d −%d, ~%d tokens of diff). Review without a head start.",
		m.FileCount, m.Additions, m.Deletions, m.EstimatedTokens,
	))
	return strings.Join(lines, "\n")
}

func briefingBlocks(m BriefingMessage) []block {
	var blocks []block
	for _, section := range briefingSections(m) {
		blocks = append(blocks, block{
			Type: "section",
			Text: blockText{Type: "mrkdwn", Text: truncate(section, maxSectionChars)},
		})
	}
	return blocks
}

func briefingSections(m BriefingMessage) []string {
	key := m.JiraKey
	if key == "" {
		key = "no ticket"
	}
	counts := fmt.Sprintf("%s · %d files · +%d −%d", key, m.FileCount, m.Additions, m.Deletions)

	sections := []string{
		header(m.PR) + "\n" + counts,
		ticketSection(m),
		"*What the PR does*\n" + esc(m.Briefing.PRSummary),
	}
	if m.JiraFetched && len(m.Briefing.TicketAlignment) > 0 {
		sections = append(sections, alignmentSection(m.Briefing.TicketAlignment))
	}
	if len(m.Briefing.WhereToLook) > 0 {
		sections = append(sections, lookSection(m.Briefing.WhereToLook))
	}
	if len(m.DiffOnlyFiles) > 0 {
		files := esc(strings.Join(m.DiffOnlyFiles, ", "))
		sections = append(sections, fmt.Sprintf("_Diff only (size limits): %s_", files))
	}
	return sections
}

func header(pr models.PullRequestSummary) string {
	return fmt.Sprintf(":clipboard: *<%s|%s#%d — %s>*", pr.URL, pr.RepoFullName, pr.Number, esc(pr.Title))
}

func ticketSection(m BriefingMessage) string {
	var body string
	if m.JiraFetched {
		body = esc(m.Briefing.TicketSummary)
	} else if m.JiraKey != "" {
		body = esc(m.JiraKey) + " couldn't be fetched."
	} else {
		body = "No linked Jira ticket found."
	}
	return "*What the ticket asks for*\n" + body
}

func alignmentSection(items []models.Alignment) string {
	lines := []string{"*Ticket vs PR*"}
	var icon string
	for _, item := range items {
		icon = ":warning:"
		if item.Status == models.AlignmentMet {
			icon = ":white_check_mark:"
		}
		lines = append(lines, fmt.Sprintf("%s %s", icon, esc(item.Note)))
	}
	return strings.Join(lines, "\n")
}

func lookSection(items []models.LookItem) string {
	lines := []string{"*Where to look*"}
	var place string
	for _, item := range items {
		place = esc(item.File)
		if item.Line > 0 {
			place = fmt.Sprintf("%s:%d", place, item.Line)
		}
		lines = append(lines, fmt.Sprintf("• `%s` — %s", place, esc(item.Why)))
	}
	return strings.Join(lines, "\n")
}

func esc(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

func truncate(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit-1]) + "…"
}
