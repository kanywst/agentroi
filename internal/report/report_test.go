package report

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/kanywst/agentroi/internal/collect"
	"github.com/kanywst/agentroi/internal/plans"
	"github.com/kanywst/agentroi/internal/pricing"
)

type fake struct{ id string }

func (f fake) Name() string                                     { return f.id }
func (f fake) Display() string                                  { return f.id }
func (f fake) Paths(collect.Options) []string                   { return []string{"/"} }
func (f fake) Collect(collect.Options) ([]collect.Usage, error) { return nil, nil }

func TestBuildReturn(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	tbl, err := pricing.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cat, _ := plans.Load()
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	until := since.Add(time.Duration(DaysPerMonth * 24 * float64(time.Hour))) // exactly one "month"
	ts := since.Add(time.Hour)
	data := []AgentData{
		// $24 of Opus 5.5 output ($20/M) + input ($4/M): 1M each.
		{C: fake{"claude-code"}, Usage: []collect.Usage{{Model: "claude-opus-5-5", Input: 1e6, Output: 1e6, Time: ts, Session: "a"}}},
		{C: fake{"cline"}, Usage: []collect.Usage{{Model: "claude-opus-5-5", Input: 1e6, Time: ts}}},
		{C: fake{"codex"}, Usage: []collect.Usage{{Model: "gpt-5.4", Input: 0, Output: 0, Time: ts}}}, // zero: skipped
	}
	ch, err := cat.Parse("claude=pro")
	if err != nil {
		t.Fatal(err)
	}
	r := Build(data, tbl, cat, map[string]plans.Choice{"claude": ch}, since, until)

	if math.Abs(r.TotalValue-24) > 1e-6 || r.TotalFee != 20 || math.Abs(r.Return-1.2) > 1e-6 {
		t.Fatalf("value=%v fee=%v return=%v", r.TotalValue, r.TotalFee, r.Return)
	}
	if math.Abs(r.AllValue-28) > 1e-6 { // BYOK spend is counted in all-value, not in the return
		t.Fatalf("all value %v", r.AllValue)
	}
	for _, s := range r.Subs {
		if s.ID == "chatgpt" {
			t.Fatalf("subscription with only zero-token usage should be hidden")
		}
	}

	var buf bytes.Buffer
	Text(&buf, r, Style{JA: true})
	out := buf.String()
	for _, want := range []string{"120%", "1.20x", "元は取れてる", "従量課金"} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q:\n%s", want, out)
		}
	}
}

func TestBigFontCoversHeadlineChars(t *testing.T) {
	for _, r := range "$0123456789,.%x" {
		if _, ok := glyphs[r]; !ok {
			t.Errorf("no glyph for %q", r)
		}
	}
	rows := big("1,234%")
	for i := 1; i < len(rows); i++ {
		if width(rows[i]) != width(rows[0]) {
			t.Fatalf("ragged rows: %q", rows)
		}
	}
}

func TestPlanParsing(t *testing.T) {
	cat, _ := plans.Load()
	for spec, usd := range map[string]float64{
		"claude=max-20x": 200, "claude-code=pro": 20, "chatgpt=plus": 20, "copilot=pro+": 39, "qwen=12.5": 12.5, "claude=$150": 150,
	} {
		ch, err := cat.Parse(spec)
		if err != nil || ch.Plan.USD != usd {
			t.Errorf("%s: %+v %v", spec, ch.Plan, err)
		}
	}
	if _, err := cat.Parse("claude=platinum"); err == nil {
		t.Error("unknown plan should fail")
	}
	if ch, ok := cat.FromCodex("pro"); !ok || ch.Source != "auto?" {
		t.Errorf("codex pro: %+v", ch)
	}
}

func TestOpencodeAttribution(t *testing.T) {
	cat, _ := plans.Load()
	for prov, want := range map[string]string{"opencode-go": "opencode", "opencode": "opencode", "github-copilot": "copilot", "anthropic": "byok"} {
		if got := SubFor(cat, "opencode", prov, ""); got != want {
			t.Errorf("%s -> %s, want %s", prov, got, want)
		}
	}
	if SubFor(cat, "claude-code", "anthropic", "") != "claude" {
		t.Error("claude-code")
	}
}

func TestZcodeAttribution(t *testing.T) {
	cat, _ := plans.Load()
	for _, c := range []struct{ prov, model, want string }{
		{"builtin:zai-coding-plan", "GLM-5.3", "zai"},
		{"account:zai-start-plan", "GLM-5.3-Flash", "zai"},
		{"", "glm-4.7", "zai"},               // older rows had no provider
		{"", "kimi-k2.6", "byok"},            // no provider and not GLM
		{"0b5e7c1a-uuid", "glm-5.3", "byok"}, // a provider the user set up
	} {
		if got := SubFor(cat, "zcode", c.prov, c.model); got != c.want {
			t.Errorf("%q %q -> %s, want %s", c.prov, c.model, got, c.want)
		}
	}
}
