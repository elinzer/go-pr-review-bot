package events

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

const (
	TypeBriefingCreated      = "briefing_created"
	TypeBriefingSkippedLarge = "briefing_skipped_large"
	TypeBriefingFailed       = "briefing_failed"
	TypeDigestSent           = "digest_sent"
)

const maxLineBytes = 1 << 20

type Event struct {
	Type            string         `json:"type"`
	TS              time.Time      `json:"ts"`
	PRURL           string         `json:"pr_url,omitempty"`
	Repo            string         `json:"repo,omitempty"`
	Number          int            `json:"number,omitempty"`
	Title           string         `json:"title,omitempty"`
	Model           string         `json:"model,omitempty"`
	JiraKey         string         `json:"jira_key,omitempty"`
	Usage           []models.Usage `json:"usage,omitempty"`
	FullFiles       []string       `json:"full_files,omitempty"`
	DiffOnlyFiles   []string       `json:"diff_only_files,omitempty"`
	BudgetExhausted bool           `json:"budget_exhausted,omitempty"`
	DryRun          bool           `json:"dry_run,omitempty"`
	Reason          string         `json:"reason,omitempty"`
	EstimatedTokens int            `json:"estimated_tokens,omitempty"`
	Files           int            `json:"files,omitempty"`
	PeriodStart     time.Time      `json:"period_start,omitzero"`
	PeriodEnd       time.Time      `json:"period_end,omitzero"`
}

type Log struct {
	Now  func() time.Time
	path string
}

func Open(path string) *Log {
	return &Log{Now: time.Now, path: path}
}

func (l *Log) Append(e Event) error {
	e.TS = l.Now().UTC()
	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return fmt.Errorf("create events dir: %w", err)
	}
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open events %s: %w", l.path, err)
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return fmt.Errorf("write event: %w", err)
	}
	return f.Close()
}

func (l *Log) Read() ([]Event, int, error) {
	f, err := os.Open(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("open events %s: %w", l.path, err)
	}
	defer f.Close()

	var out []Event
	unreadable := 0
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var e Event
		if err := json.Unmarshal(line, &e); err != nil || e.Type == "" {
			unreadable++
			continue
		}
		out = append(out, e)
	}
	if err := scanner.Err(); err != nil {
		return out, unreadable, fmt.Errorf("read events %s: %w", l.path, err)
	}
	return out, unreadable, nil
}
