package poller

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elinzer/go-pr-review-bot/internal/briefer"
	"github.com/elinzer/go-pr-review-bot/internal/budget"
	"github.com/elinzer/go-pr-review-bot/internal/events"
	"github.com/elinzer/go-pr-review-bot/internal/models"
	"github.com/elinzer/go-pr-review-bot/internal/notify"
	"github.com/elinzer/go-pr-review-bot/internal/state"
)

type fakeNotifier struct {
	briefings []notify.BriefingMessage
	tooLarge  []notify.TooLargeMessage
	texts     []string
	err       error
}

func (f *fakeNotifier) PostBriefing(ctx context.Context, m notify.BriefingMessage) error {
	if f.err != nil {
		return f.err
	}
	f.briefings = append(f.briefings, m)
	return nil
}

func (f *fakeNotifier) PostTooLarge(ctx context.Context, m notify.TooLargeMessage) error {
	if f.err != nil {
		return f.err
	}
	f.tooLarge = append(f.tooLarge, m)
	return nil
}

func (f *fakeNotifier) PostText(ctx context.Context, text string) error {
	if f.err != nil {
		return f.err
	}
	f.texts = append(f.texts, text)
	return nil
}

func newRunner(t *testing.T, gh *fakeGitHub, model *fakeModel, notifier *fakeNotifier) *Runner {
	t.Helper()
	now := func() time.Time { return time.Date(2026, 11, 18, 10, 0, 0, 0, time.Local) }

	st, err := state.Load(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("loading state: %v", err)
	}
	st.Now = now
	log := events.Open(filepath.Join(t.TempDir(), "events.jsonl"))
	log.Now = now

	return &Runner{
		Pipeline:     &Pipeline{GitHub: gh, Jira: &fakeJira{}, Model: model, Budget: budget.TokenBudget},
		GitHub:       gh,
		Notifier:     notifier,
		State:        st,
		Events:       log,
		Model:        "claude-opus-5-5",
		PerPRTimeout: time.Minute,
		Now:          now,
	}
}

func runOnce(t *testing.T, r *Runner) {
	t.Helper()
	if err := r.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce error: %v", err)
	}
}

func eventsOfType(t *testing.T, r *Runner, eventType string) []events.Event {
	t.Helper()
	all, _, err := r.Events.Read()
	if err != nil {
		t.Fatalf("reading events: %v", err)
	}
	var matching []events.Event
	for _, e := range all {
		if e.Type == eventType {
			matching = append(matching, e)
		}
	}
	return matching
}

func onePR() (models.PullRequestSummary, *fakeGitHub) {
	pr := summary(1, "main")
	return pr, &fakeGitHub{
		prs:  []models.PullRequestSummary{pr},
		ctxs: map[string]models.PRContext{pr.URL: changed("a.go")},
	}
}

func workingModel() *fakeModel {
	return &fakeModel{
		briefing: models.Briefing{PRSummary: "Adds x."},
		usage:    []models.Usage{{Model: "claude-opus-5-5", InputTokens: 1234, OutputTokens: 56}},
	}
}

func TestRunOnceBriefsPostsAndRecords(t *testing.T) {
	pr, gh := onePR()
	notifier := &fakeNotifier{}
	r := newRunner(t, gh, workingModel(), notifier)

	runOnce(t, r)

	if len(notifier.briefings) != 1 {
		t.Errorf("posted %d briefings, want 1", len(notifier.briefings))
	}
	if !r.State.IsDone(pr.URL) {
		t.Error("PR is not marked done")
	}
	created := eventsOfType(t, r, events.TypeBriefingCreated)
	if len(created) != 1 {
		t.Fatalf("got %d briefing_created events, want 1", len(created))
	}
	if e := created[0]; len(e.Usage) != 1 || e.Usage[0].InputTokens != 1234 || e.DryRun || e.PRURL != pr.URL {
		t.Errorf("event = %+v, want the PR, its usage and DryRun false", e)
	}
}

func TestRunOnceSkipsDonePRs(t *testing.T) {
	pr, gh := onePR()
	model, notifier := workingModel(), &fakeNotifier{}
	r := newRunner(t, gh, model, notifier)
	if err := r.State.MarkBriefed(pr.URL); err != nil {
		t.Fatalf("marking briefed: %v", err)
	}

	runOnce(t, r)

	if model.calls != 0 || len(notifier.briefings) != 0 {
		t.Errorf("model calls = %d, posts = %d, want none", model.calls, len(notifier.briefings))
	}
}

func TestRunOnceTooLargePostsNotice(t *testing.T) {
	pr, gh := onePR()
	gh.ctxs[pr.URL] = tooLargeContext()
	model, notifier := workingModel(), &fakeNotifier{}
	r := newRunner(t, gh, model, notifier)

	runOnce(t, r)

	if len(notifier.tooLarge) != 1 || len(notifier.briefings) != 0 {
		t.Errorf("posted %d too-large notices and %d briefings, want 1 and 0", len(notifier.tooLarge), len(notifier.briefings))
	}
	if !r.State.IsDone(pr.URL) {
		t.Error("PR is not marked done")
	}
	if n := len(eventsOfType(t, r, events.TypeBriefingSkippedLarge)); n != 1 {
		t.Errorf("got %d briefing_skipped_large events, want 1", n)
	}
	if model.calls != 0 {
		t.Errorf("model calls = %d, want 0", model.calls)
	}
}

func TestRunOnceGivesUpAfterThreeModelFailures(t *testing.T) {
	pr, gh := onePR()
	model := &fakeModel{err: &briefer.Error{Reason: "model call failed"}}
	notifier := &fakeNotifier{}
	r := newRunner(t, gh, model, notifier)

	for run := 1; run <= 3; run++ {
		runOnce(t, r)
		if got, want := r.State.IsDone(pr.URL), run == 3; got != want {
			t.Errorf("after run %d: IsDone = %v, want %v", run, got, want)
		}
	}
	if n := len(eventsOfType(t, r, events.TypeBriefingFailed)); n != 3 {
		t.Errorf("got %d briefing_failed events, want 3", n)
	}

	runOnce(t, r)
	if model.calls != 3 {
		t.Errorf("model calls = %d, want 3", model.calls)
	}
	if len(notifier.briefings) != 0 {
		t.Errorf("posted %d briefings, want 0", len(notifier.briefings))
	}
}

func TestRunOnceSlackFailureDoesNotMarkBriefed(t *testing.T) {
	pr, gh := onePR()
	r := newRunner(t, gh, workingModel(), &fakeNotifier{err: errors.New("status 500")})

	runOnce(t, r)

	if r.State.IsDone(pr.URL) {
		t.Error("PR is marked done, want it retried")
	}
	failed := eventsOfType(t, r, events.TypeBriefingFailed)
	if len(failed) != 1 {
		t.Fatalf("got %d briefing_failed events, want 1", len(failed))
	}
	if !strings.HasPrefix(failed[0].Reason, "slack: ") {
		t.Errorf("Reason = %q, want it to start with %q", failed[0].Reason, "slack: ")
	}
	if len(failed[0].Usage) != 1 || failed[0].Usage[0].InputTokens != 1234 {
		t.Errorf("Usage = %+v, want the model's usage", failed[0].Usage)
	}
}

func TestRunOnceDryRunDoesNotPost(t *testing.T) {
	pr, gh := onePR()
	notifier := &fakeNotifier{}
	r := newRunner(t, gh, workingModel(), notifier)
	r.DryRun = true

	runOnce(t, r)

	if n := len(notifier.briefings) + len(notifier.tooLarge) + len(notifier.texts); n != 0 {
		t.Errorf("posted %d messages, want 0", n)
	}
	if !r.State.IsDone(pr.URL) {
		t.Error("PR is not marked done")
	}
	created := eventsOfType(t, r, events.TypeBriefingCreated)
	if len(created) != 1 || !created[0].DryRun {
		t.Errorf("events = %+v, want one briefing_created with DryRun true", created)
	}
}

func TestRunOnceGitHubErrorOnOnePRContinues(t *testing.T) {
	first, gh := onePR()
	second := summary(2, "main")
	gh.prs = append(gh.prs, second)
	gh.ctxs[second.URL] = changed("b.go")
	gh.ctxErr = map[string]error{first.URL: errors.New("status 502")}
	r := newRunner(t, gh, workingModel(), &fakeNotifier{})

	runOnce(t, r)

	if r.State.IsDone(first.URL) {
		t.Error("first PR is marked done, want it retried")
	}
	if !r.State.IsDone(second.URL) {
		t.Error("second PR is not marked done")
	}
	if n := len(eventsOfType(t, r, events.TypeBriefingFailed)); n != 0 {
		t.Errorf("got %d briefing_failed events, want 0", n)
	}
}

func TestRunOnceSendsDigestOncePerWeek(t *testing.T) {
	notifier := &fakeNotifier{}
	r := newRunner(t, &fakeGitHub{}, workingModel(), notifier)

	runOnce(t, r)
	runOnce(t, r)

	if len(notifier.texts) != 1 {
		t.Errorf("posted %d digests, want 1", len(notifier.texts))
	}
	sent := eventsOfType(t, r, events.TypeDigestSent)
	if len(sent) != 1 {
		t.Fatalf("got %d digest_sent events, want 1", len(sent))
	}
	if want := time.Date(2026, 11, 16, 9, 0, 0, 0, time.Local); !sent[0].PeriodEnd.Equal(want) {
		t.Errorf("PeriodEnd = %v, want %v", sent[0].PeriodEnd, want)
	}
}
