package report

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/kanywst/agentroi/internal/collect"
	"github.com/kanywst/agentroi/internal/history"
	"github.com/kanywst/agentroi/internal/plans"
	"github.com/kanywst/agentroi/internal/pricing"
)

func TestPlanFitFromWeeklyPeak(t *testing.T) {
	cat, _ := plans.Load()
	claude := cat.Sub("claude")
	week := 7 * 24 * time.Hour
	at := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		plan, cheapest string
		peak           float64
	}{
		{"max-5x", "Pro", 10},    // 10% of Max 5x is 50% of Pro
		{"max-5x", "Max 5x", 40}, // 200% of Pro, 20% of Ultra
		{"max-5x", "Ultra", 90},  // 450% of Pro, over the headroom on Max 5x, 45% of Ultra
		{"ultra", "", 95},        // nothing bigger than Ultra
		{"pro", "Max 5x", 100},   // a capped Pro user: 20% of Max 5x
	}
	for _, c := range cases {
		cur := claude.Find(c.plan)
		rows := quotaRows([]collect.Quota{
			{Window: 5 * time.Hour, UsedPct: 99, At: at},
			{Window: week, UsedPct: c.peak / 2, At: at},
			{Window: week, UsedPct: c.peak, At: at.Add(time.Hour)},
		})
		f := planFit(claude, *cur, rows)
		if f == nil || f.PeakPct != c.peak || f.Cheapest != c.cheapest {
			t.Fatalf("%s at %v%%: %+v", c.plan, c.peak, f)
		}
	}
	// no weekly reading, or a plan without a published capacity: no verdict
	if f := planFit(claude, *claude.Find("max-5x"), quotaRows([]collect.Quota{{Window: 5 * time.Hour, UsedPct: 50, At: at}})); f != nil {
		t.Fatalf("5h only: %+v", f)
	}
	if f := planFit(claude, *claude.Find("team-premium"), quotaRows([]collect.Quota{{Window: week, UsedPct: 50, At: at}})); f != nil {
		t.Fatalf("team: %+v", f)
	}
}

func TestQuotaAndFitRendered(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	tbl, _ := pricing.Load("")
	cat, _ := plans.Load()
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	until := since.AddDate(0, 0, 30)
	ts := since.Add(time.Hour)
	data := []AgentData{{
		C:      fake{"claude-code"},
		Usage:  []collect.Usage{{Model: "claude-opus-5-5", Output: 1e6, Time: ts}},
		Quotas: []collect.Quota{{Agent: "claude-code", Window: 7 * 24 * time.Hour, UsedPct: 12, At: ts}},
	}}
	ch, _ := cat.Parse("claude=max-5x")
	r := Build(data, tbl, cat, map[string]plans.Choice{"claude": ch}, since, until)
	var buf bytes.Buffer
	Text(&buf, r, Style{})
	for _, want := range []string{"limits used: 7d peak 12%", "Pro 60%", "Pro would fit: save $80/mo"} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("missing %q in\n%s", want, buf.String())
		}
	}
	if r.Daily["2026-11-01"]["claude"] == 0 {
		t.Fatalf("daily value not recorded: %+v", r.Daily)
	}
}

func TestHistoryMonths(t *testing.T) {
	s := history.Load("")
	now := time.Date(2026, 11, 16, 0, 0, 0, 0, time.Local)
	s.Merge(map[string]map[string]float64{"2026-10-03": {"claude": 300}, "2026-10-04": {"claude": 100, "byok": 50}}, now)
	s.Merge(map[string]map[string]float64{"2026-11-01": {"claude": 40}}, now) // October stays
	rows := HistoryRows(s.Months(now), map[string]float64{"claude": 100}, now)
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	oct, nov := rows[0], rows[1]
	if oct.Total != 450 || oct.PaidUSD != 400 || oct.Return != 4 || oct.Days != 2 || oct.Partly {
		t.Fatalf("october %+v", oct)
	}
	// 40 in the first 15 days of a 30-day month is a pace of 80
	if !nov.Partly || math.Abs(nov.PaceUSD-80) > 1e-6 || math.Abs(nov.PaceRet-0.8) > 1e-6 {
		t.Fatalf("november %+v", nov)
	}
	var buf bytes.Buffer
	History(&buf, rows, Style{})
	if !strings.Contains(buf.String(), "2026-11*") || !strings.Contains(buf.String(), "4.00x") {
		t.Fatalf("render:\n%s", buf.String())
	}
}
