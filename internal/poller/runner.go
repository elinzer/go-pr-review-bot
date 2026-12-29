package poller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/elinzer/go-pr-review-bot/internal/briefer"
	"github.com/elinzer/go-pr-review-bot/internal/digest"
	"github.com/elinzer/go-pr-review-bot/internal/events"
	"github.com/elinzer/go-pr-review-bot/internal/models"
	"github.com/elinzer/go-pr-review-bot/internal/notify"
	"github.com/elinzer/go-pr-review-bot/internal/state"
)

const maxFailures = 3

type Notifier interface {
	PostBriefing(ctx context.Context, m notify.BriefingMessage) error
	PostTooLarge(ctx context.Context, m notify.TooLargeMessage) error
	PostText(ctx context.Context, text string) error
}

type Runner struct {
	Pipeline     *Pipeline
	GitHub       GitHub
	Notifier     Notifier
	State        *state.State
	Events       *events.Log
	DryRun       bool
	Model        string
	PerPRTimeout time.Duration
	Now          func() time.Time
}

func (r *Runner) RunOnce(ctx context.Context) error {
	prs, err := r.GitHub.ListTeamReviewRequests(ctx)
	if err != nil {
		return fmt.Errorf("listing review requests: %w", err)
	}
	pending := r.State.Pending(prs)
	slog.Info("polled for review requests", "open_prs", len(prs), "pending", len(pending))
	for _, pr := range pending {
		if err := r.handlePR(ctx, pr); err != nil {
			return err
		}
	}
	r.sendDigest(ctx)
	return nil
}

func (r *Runner) handlePR(ctx context.Context, pr models.PullRequestSummary) error {
	result, err := r.prepare(ctx, pr)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var briefErr *briefer.Error
		if errors.As(err, &briefErr) {
			slog.Error("briefing failed", "pr", pr.URL, "error", err)
			return r.recordFailure(pr, briefErr.Reason, briefErr.Usage)
		}
		slog.Error("could not prepare PR, will retry next run", "pr", pr.URL, "error", err)
		return nil
	}

	if r.DryRun {
		slog.Info("dry run, not posting", "pr", pr.URL, "text", result.text())
		if err := r.State.MarkDryRun(pr.URL); err != nil {
			return err
		}
	} else {
		if err := r.post(ctx, result); err != nil {
			slog.Error("posting to Slack failed", "pr", pr.URL, "error", err)
			return r.recordFailure(pr, "slack: "+err.Error(), result.Usage)
		}
		if err := r.State.MarkBriefed(pr.URL); err != nil {
			return err
		}
	}

	r.record(r.successEvent(pr, result))
	return nil
}

func (r *Runner) prepare(ctx context.Context, pr models.PullRequestSummary) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, r.PerPRTimeout)
	defer cancel()
	return r.Pipeline.Prepare(ctx, pr)
}

func (r *Runner) post(ctx context.Context, result Result) error {
	if result.Kind == KindTooLarge {
		return r.Notifier.PostTooLarge(ctx, result.TooLarge)
	}
	return r.Notifier.PostBriefing(ctx, result.Briefing)
}

func (r Result) text() string {
	if r.Kind == KindTooLarge {
		return notify.RenderTooLargeText(r.TooLarge)
	}
	return notify.RenderBriefingText(r.Briefing)
}

func (r *Runner) recordFailure(pr models.PullRequestSummary, reason string, usage []models.Usage) error {
	r.record(events.Event{
		Type:   events.TypeBriefingFailed,
		PRURL:  pr.URL,
		Model:  r.Model,
		Reason: reason,
		Usage:  usage,
	})

	n, err := r.State.IncrementFailed(pr.URL)
	if err != nil {
		return err
	}
	if n < maxFailures {
		return nil
	}
	slog.Error("giving up on PR after repeated failures", "pr", pr.URL, "failures", n)
	return r.State.MarkSkippedManual(pr.URL)
}

func (r *Runner) successEvent(pr models.PullRequestSummary, result Result) events.Event {
	e := events.Event{
		PRURL:  pr.URL,
		Repo:   pr.RepoFullName,
		Number: pr.Number,
		Title:  pr.Title,
		DryRun: r.DryRun,
	}
	if result.Kind == KindTooLarge {
		e.Type = events.TypeBriefingSkippedLarge
		e.EstimatedTokens = result.EstimatedTokens
		e.Files = result.TooLarge.FileCount
		return e
	}
	e.Type = events.TypeBriefingCreated
	e.Model = r.Model
	e.JiraKey = result.JiraKey
	e.Usage = result.Usage
	e.FullFiles = result.FullFiles
	e.DiffOnlyFiles = result.DiffOnlyFiles
	e.BudgetExhausted = result.BudgetExhausted
	return e
}

func (r *Runner) record(e events.Event) {
	if err := r.Events.Append(e); err != nil {
		slog.Error("could not write event", "type", e.Type, "pr", e.PRURL, "error", err)
	}
}

func (r *Runner) sendDigest(ctx context.Context) {
	evts, unreadable, err := r.Events.Read()
	if err != nil {
		slog.Error("could not read events for digest", "error", err)
		return
	}
	now := r.Now()
	if !digest.Due(evts, now) {
		return
	}

	until := digest.Boundary(now)
	since := until.AddDate(0, 0, -7)
	text := digest.Render(digest.Compute(evts, since, until), unreadable)
	if r.DryRun {
		slog.Info("dry run, not posting digest", "text", text)
	} else if err := r.Notifier.PostText(ctx, text); err != nil {
		slog.Error("posting digest failed", "error", err)
		return
	}
	r.record(events.Event{Type: events.TypeDigestSent, PeriodStart: since, PeriodEnd: until})
}
