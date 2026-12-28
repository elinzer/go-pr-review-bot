package briefer

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/elinzer/go-pr-review-bot/internal/models"
	"github.com/elinzer/go-pr-review-bot/internal/prompt"
)

const MaxLookItems = 6

type MessageCreator interface {
	CreateMessage(ctx context.Context, system, user string, schema map[string]any) (string, models.Usage, error)
}

type Error struct {
	Reason string
	Usage  []models.Usage
	Err    error
}

func (e *Error) Error() string {
	if e.Err == nil {
		return e.Reason
	}
	return e.Reason + ": " + e.Err.Error()
}

func (e *Error) Unwrap() error {
	return e.Err
}

type Briefer struct {
	Client MessageCreator
}

func (b *Briefer) Brief(ctx context.Context, pr models.PRContext, jira *models.JiraContext, jiraKey string) (models.Briefing, []models.Usage, error) {
	text, callUsage, err := b.Client.CreateMessage(ctx, prompt.System, prompt.BuildUser(pr, jira, jiraKey), prompt.Schema())

	var usage []models.Usage
	if callUsage.Model != "" {
		usage = append(usage, callUsage)
	}
	if err != nil {
		return models.Briefing{}, nil, &Error{Reason: "model call failed", Usage: usage, Err: err}
	}

	var briefing models.Briefing
	if err := json.Unmarshal([]byte(text), &briefing); err != nil {
		return models.Briefing{}, nil, &Error{Reason: "unparseable briefing", Usage: usage, Err: err}
	}
	if strings.TrimSpace(briefing.PRSummary) == "" {
		return models.Briefing{}, nil, &Error{Reason: "empty briefing", Usage: usage}
	}

	briefing.WhereToLook = cleanLookItems(briefing.WhereToLook, pr.ChangedFilePaths())
	if jira == nil {
		briefing.TicketSummary = ""
		briefing.TicketAlignment = nil
	} else {
		briefing.TicketAlignment = cleanAlignment(briefing.TicketAlignment)
	}
	return briefing, usage, nil
}

func cleanLookItems(items []models.LookItem, changed map[string]struct{}) []models.LookItem {
	var kept []models.LookItem
	for _, item := range items {
		if _, ok := changed[item.File]; !ok {
			continue
		}
		if item.Line < 0 {
			item.Line = 0
		}
		kept = append(kept, item)
		if len(kept) >= MaxLookItems {
			break
		}
	}
	return kept
}

func cleanAlignment(items []models.Alignment) []models.Alignment {
	var kept []models.Alignment
	for _, item := range items {
		if item.Status.Valid() {
			kept = append(kept, item)
		}
	}
	return kept
}
