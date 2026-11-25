package events

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

var fixed = time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

func newTestLog(t *testing.T) (*Log, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "briefings.jsonl")
	l := Open(path)
	l.Now = func() time.Time { return fixed }
	return l, path
}

func TestAppendThenRead(t *testing.T) {
	l, _ := newTestLog(t)
	err := l.Append(Event{
		Type:  TypeBriefingCreated,
		PRURL: "u",
		Usage: []models.Usage{{Model: "claude-opus-5-5", InputTokens: 100, OutputTokens: 20}},
	})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}

	got, unreadable, err := l.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(got) != 1 || unreadable != 0 {
		t.Fatalf("Read = %d events, %d unreadable; want 1, 0", len(got), unreadable)
	}
	e := got[0]
	if e.Type != TypeBriefingCreated {
		t.Errorf("Type = %q, want %q", e.Type, TypeBriefingCreated)
	}
	if e.PRURL != "u" {
		t.Errorf("PRURL = %q, want u", e.PRURL)
	}
	if len(e.Usage) != 1 || e.Usage[0].InputTokens != 100 {
		t.Errorf("Usage = %+v, want one entry with InputTokens 100", e.Usage)
	}
	if !e.TS.Equal(fixed) {
		t.Errorf("TS = %v, want %v", e.TS, fixed)
	}
}

func TestAppendOmitsUnsetFields(t *testing.T) {
	l, path := newTestLog(t)
	if err := l.Append(Event{Type: TypeDigestSent, PeriodEnd: fixed}); err != nil {
		t.Fatalf("Append: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var line map[string]any
	if err := json.Unmarshal(raw, &line); err != nil {
		t.Fatalf("unmarshal %q: %v", raw, err)
	}
	for _, key := range []string{"pr_url", "usage", "period_start", "dry_run"} {
		if _, ok := line[key]; ok {
			t.Errorf("key %q present in %s, want absent", key, raw)
		}
	}
	if _, ok := line["period_end"]; !ok {
		t.Errorf("key period_end missing from %s", raw)
	}
}

func TestReadMissingFile(t *testing.T) {
	l := Open(filepath.Join(t.TempDir(), "nope.jsonl"))
	got, unreadable, err := l.Read()
	if got != nil || unreadable != 0 || err != nil {
		t.Errorf("Read = %v, %d, %v; want nil, 0, nil", got, unreadable, err)
	}
}

func TestReadCountsUnreadableLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "briefings.jsonl")
	valid := `{"type":"briefing_created","ts":"2026-11-18T12:00:00Z","pr_url":"u"}`
	contents := strings.Join([]string{
		valid,
		"{broken",
		"",
		`{"ts":"2026-11-18T12:00:00Z"}`,
		valid,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}

	got, unreadable, err := Open(path).Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(got) != 2 || unreadable != 2 {
		t.Errorf("Read = %d events, %d unreadable; want 2, 2", len(got), unreadable)
	}
}
