package digest

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/elinzer/go-pr-review-bot/internal/events"
	"github.com/elinzer/go-pr-review-bot/internal/models"
)

type Price struct {
	InputPerM  float64
	OutputPerM float64
}

var Prices = map[string]Price{
	"claude-opus-5-5": {InputPerM: 4.00, OutputPerM: 20.00},
	"claude-opus-4-8": {InputPerM: 5.00, OutputPerM: 25.00},
}

type Summary struct {
	Since           time.Time
	Until           time.Time
	Briefed         int
	SkippedLarge    int
	Failed          int
	BudgetExhausted int
	UnpricedCalls   int
	TotalCost       float64
	MedianCost      float64
	MaxCost         float64
	MaxCostPR       string
}

func Boundary(now time.Time) time.Time {
	daysSinceMonday := (int(now.Weekday()) + 6) % 7
	monday := nineAM(now, now.Day()-daysSinceMonday)
	if monday.After(now) {
		monday = nineAM(now, now.Day()-daysSinceMonday-7)
	}
	return monday
}

func nineAM(now time.Time, day int) time.Time {
	return time.Date(now.Year(), now.Month(), day, 9, 0, 0, 0, now.Location())
}

func Due(evts []events.Event, now time.Time) bool {
	boundary := Boundary(now)
	for _, e := range evts {
		if e.Type == events.TypeDigestSent && !e.PeriodEnd.Before(boundary) {
			return false
		}
	}
	return true
}

func Compute(evts []events.Event, since, until time.Time) Summary {
	s := Summary{Since: since, Until: until}
	var costs []float64

	for _, e := range evts {
		if e.TS.Before(since) || !e.TS.Before(until) {
			continue
		}

		cost, unpriced := usageCost(e.Usage)
		s.TotalCost += cost
		s.UnpricedCalls += unpriced

		switch e.Type {
		case events.TypeBriefingCreated:
			s.Briefed++
			if e.BudgetExhausted {
				s.BudgetExhausted++
			}
			costs = append(costs, cost)
			if cost > s.MaxCost {
				s.MaxCost = cost
				s.MaxCostPR = e.PRURL
			}
		case events.TypeBriefingSkippedLarge:
			s.SkippedLarge++
		case events.TypeBriefingFailed:
			s.Failed++
		}
	}

	s.MedianCost = median(costs)
	return s
}

func usageCost(usage []models.Usage) (cost float64, unpriced int) {
	for _, u := range usage {
		price, ok := Prices[u.Model]
		if !ok {
			unpriced++
			continue
		}
		cost += float64(u.InputTokens) / 1e6 * price.InputPerM
		cost += float64(u.OutputTokens) / 1e6 * price.OutputPerM
	}
	return cost, unpriced
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	ordered := slices.Sorted(slices.Values(values))
	mid := len(ordered) / 2
	if len(ordered)%2 == 1 {
		return ordered[mid]
	}
	return (ordered[mid-1] + ordered[mid]) / 2
}

func Render(s Summary, unreadable int) string {
	cost := fmt.Sprintf("Cost: $%.2f total · $%.2f median", s.TotalCost, s.MedianCost)
	if s.MaxCostPR != "" {
		cost += fmt.Sprintf(" · $%.2f max (<%s|max PR>)", s.MaxCost, s.MaxCostPR)
	}

	lines := []string{
		fmt.Sprintf("*PR briefings: %s – %s*", s.Since.Format("Jan 2"), s.Until.Format("Jan 2")),
		fmt.Sprintf("Briefed: %d · Too large: %d · Failed: %d", s.Briefed, s.SkippedLarge, s.Failed),
		cost,
		fmt.Sprintf("Full-file budget ran out on %d PRs", s.BudgetExhausted),
	}
	if s.UnpricedCalls > 0 {
		lines = append(lines, fmt.Sprintf("%d calls on unpriced models", s.UnpricedCalls))
	}
	if unreadable > 0 {
		lines = append(lines, fmt.Sprintf("%d unreadable log lines skipped", unreadable))
	}
	return strings.Join(lines, "\n")
}
