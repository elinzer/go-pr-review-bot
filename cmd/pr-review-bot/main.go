package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/elinzer/go-pr-review-bot/internal/anthropicclient"
	"github.com/elinzer/go-pr-review-bot/internal/briefer"
	"github.com/elinzer/go-pr-review-bot/internal/budget"
	"github.com/elinzer/go-pr-review-bot/internal/config"
	"github.com/elinzer/go-pr-review-bot/internal/digest"
	"github.com/elinzer/go-pr-review-bot/internal/events"
	"github.com/elinzer/go-pr-review-bot/internal/ghclient"
	"github.com/elinzer/go-pr-review-bot/internal/jira"
	"github.com/elinzer/go-pr-review-bot/internal/models"
	"github.com/elinzer/go-pr-review-bot/internal/notify"
	"github.com/elinzer/go-pr-review-bot/internal/poller"
	"github.com/elinzer/go-pr-review-bot/internal/state"
)

const perPRTimeout = 6 * time.Minute

var version = "dev"

type app struct {
	cfg      config.Config
	github   *ghclient.Client
	slack    *notify.Slack
	pipeline *poller.Pipeline
}

func main() {
	os.Exit(run())
}

func run() int {
	prURL := flag.String("pr", "", "brief one pull request `url`, print it, and exit")
	post := flag.Bool("post", false, "with -pr, also post the briefing to Slack")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return 0
	}
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "unexpected argument %q (use -pr <url> to brief one PR)\n", flag.Arg(0))
		return 2
	}
	if *post && *prURL == "" {
		fmt.Fprintln(os.Stderr, "-post requires -pr")
		return 2
	}

	cfg, err := config.Load(true)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel(cfg.LogLevel)})))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a := newApp(cfg)
	if *prURL != "" {
		err = a.briefOne(ctx, *prURL, *post)
	} else {
		err = a.poll(ctx)
	}
	if err != nil {
		slog.Error("run failed", "error", err)
		return 1
	}
	return 0
}

func newApp(cfg config.Config) *app {
	github := ghclient.New(cfg.GitHubPAT, cfg.GitHubTeamSlug, cfg.PRMaxAgeDays, cfg.HTTPTimeout)
	return &app{
		cfg:    cfg,
		github: github,
		slack:  notify.NewSlack(cfg.SlackWebhookURL, cfg.HTTPTimeout),
		pipeline: &poller.Pipeline{
			GitHub:      github,
			Jira:        jira.New(cfg.JiraBaseURL, cfg.JiraEmail, cfg.JiraAPIToken, cfg.HTTPTimeout),
			Model:       &briefer.Briefer{Client: anthropicclient.New(cfg.AnthropicAPIKey, cfg.Model, cfg.AnthropicTimeout)},
			ProjectKeys: cfg.JiraProjectKeys,
			Budget:      budget.TokenBudget,
		},
	}
}

func (a *app) poll(ctx context.Context) error {
	st, err := state.Load(a.cfg.StatePath)
	if err != nil {
		return err
	}
	runner := &poller.Runner{
		Pipeline:     a.pipeline,
		GitHub:       a.github,
		Notifier:     a.slack,
		State:        st,
		Events:       events.Open(a.cfg.EventsPath),
		DryRun:       a.cfg.DryRun,
		Model:        a.cfg.Model,
		PerPRTimeout: perPRTimeout,
		Now:          time.Now,
	}
	return runner.RunOnce(ctx)
}

func (a *app) briefOne(ctx context.Context, url string, post bool) error {
	pr, err := a.github.GetPullRequest(ctx, url)
	if err != nil {
		return err
	}

	prepareCtx, cancel := context.WithTimeout(ctx, perPRTimeout)
	defer cancel()
	result, err := a.pipeline.Prepare(prepareCtx, pr)
	if err != nil {
		var briefErr *briefer.Error
		if errors.As(err, &briefErr) {
			printUsage(briefErr.Usage)
		}
		return err
	}

	if result.Kind == poller.KindTooLarge {
		fmt.Println(notify.RenderTooLargeText(result.TooLarge))
	} else {
		fmt.Println(notify.RenderBriefingText(result.Briefing))
	}
	printUsage(result.Usage)

	if !post {
		return nil
	}
	if a.cfg.DryRun {
		slog.Warn("DRY_RUN is set, not posting to Slack")
		return nil
	}
	if result.Kind == poller.KindTooLarge {
		return a.slack.PostTooLarge(ctx, result.TooLarge)
	}
	return a.slack.PostBriefing(ctx, result.Briefing)
}

func printUsage(usage []models.Usage) {
	for _, u := range usage {
		cost := "unknown"
		if price, ok := digest.Prices[u.Model]; ok {
			cost = fmt.Sprintf("$%.4f", (float64(u.InputTokens)*price.InputPerM+float64(u.OutputTokens)*price.OutputPerM)/1e6)
		}
		fmt.Fprintf(os.Stderr, "%s in=%d out=%d cost≈%s\n", u.Model, u.InputTokens, u.OutputTokens, cost)
	}
}

func logLevel(name string) slog.Level {
	var level slog.Level
	if err := level.UnmarshalText([]byte(name)); err != nil {
		return slog.LevelInfo
	}
	return level
}
