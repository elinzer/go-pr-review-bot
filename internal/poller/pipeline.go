package poller

import (
	"context"
	"log/slog"
	"slices"

	"github.com/elinzer/go-pr-review-bot/internal/budget"
	"github.com/elinzer/go-pr-review-bot/internal/jira"
	"github.com/elinzer/go-pr-review-bot/internal/models"
	"github.com/elinzer/go-pr-review-bot/internal/notify"
)

type GitHub interface {
	ListTeamReviewRequests(ctx context.Context) ([]models.PullRequestSummary, error)
	GetPRContext(ctx context.Context, summary models.PullRequestSummary) (models.PRContext, error)
	GetFileContent(ctx context.Context, repo, path, ref string) (string, error)
}

type Jira interface {
	FetchTicket(ctx context.Context, key string) (*models.JiraContext, error)
}

type Model interface {
	Brief(ctx context.Context, pr models.PRContext, jira *models.JiraContext, jiraKey string) (models.Briefing, []models.Usage, error)
}

type Kind int

const (
	KindBriefing Kind = iota
	KindTooLarge
)

type Result struct {
	Kind            Kind
	JiraKey         string
	Briefing        notify.BriefingMessage
	TooLarge        notify.TooLargeMessage
	Usage           []models.Usage
	FullFiles       []string
	DiffOnlyFiles   []string
	BudgetExhausted bool
	EstimatedTokens int
}

type Pipeline struct {
	GitHub      GitHub
	Jira        Jira
	Model       Model
	ProjectKeys []string
	Budget      int
}

func (p *Pipeline) Prepare(ctx context.Context, summary models.PullRequestSummary) (Result, error) {
	pr, err := p.GitHub.GetPRContext(ctx, summary)
	if err != nil {
		return Result{}, err
	}

	key := jira.ExtractKey(summary.Branch, summary.Body, p.ProjectKeys)
	var ticket *models.JiraContext
	if key != "" {
		t, err := p.Jira.FetchTicket(ctx, key)
		if err != nil {
			slog.Warn("could not fetch Jira ticket", "key", key, "error", err)
		} else {
			ticket = t
		}
	}

	diff := budget.DiffTokens(pr)
	fileCount := len(pr.Files) + len(pr.OtherChanges)
	additions, deletions := pr.Totals()

	if diff > p.Budget {
		title := ""
		if ticket != nil {
			title = ticket.Title
		}
		return Result{
			Kind:            KindTooLarge,
			JiraKey:         key,
			EstimatedTokens: diff,
			TooLarge: notify.TooLargeMessage{
				PR:              summary,
				JiraKey:         key,
				JiraTitle:       title,
				FileCount:       fileCount,
				Additions:       additions,
				Deletions:       deletions,
				EstimatedTokens: diff,
			},
		}, nil
	}

	contents, failed := p.loadContents(ctx, pr)
	sel := budget.Select(diff, contents, p.Budget)
	for i, f := range pr.Files {
		if slices.Contains(sel.Full, f.Path) {
			pr.Files[i].FullContent = contents[f.Path]
		}
	}
	diffOnly := append(sel.DiffOnly, failed...)
	slices.Sort(diffOnly)

	briefing, usage, err := p.Model.Brief(ctx, pr, ticket, key)
	if err != nil {
		return Result{Usage: usage}, err
	}

	return Result{
		Kind:            KindBriefing,
		JiraKey:         key,
		Usage:           usage,
		FullFiles:       sel.Full,
		DiffOnlyFiles:   diffOnly,
		BudgetExhausted: sel.BudgetExhausted,
		EstimatedTokens: diff,
		Briefing: notify.BriefingMessage{
			PR:            summary,
			JiraKey:       key,
			JiraFetched:   ticket != nil,
			FileCount:     fileCount,
			Additions:     additions,
			Deletions:     deletions,
			Briefing:      briefing,
			DiffOnlyFiles: diffOnly,
		},
	}, nil
}

func (p *Pipeline) loadContents(ctx context.Context, pr models.PRContext) (contents map[string]string, failed []string) {
	contents = map[string]string{}
	for _, path := range budget.Eligible(pr) {
		text, err := p.GitHub.GetFileContent(ctx, pr.Summary.RepoFullName, path, pr.Summary.HeadSHA)
		if err != nil {
			slog.Warn("could not fetch file, using its diff only", "path", path, "error", err)
			failed = append(failed, path)
			continue
		}
		contents[path] = text
	}
	return contents, failed
}
