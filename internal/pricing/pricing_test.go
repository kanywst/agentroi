package pricing

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kanywst/agentroi/internal/collect"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9*math.Max(1, math.Abs(b)) }

func table(t *testing.T) *Table {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir()) // ignore any user cache
	t.Setenv("HOME", t.TempDir())
	tb, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	return tb
}

func TestResolve(t *testing.T) {
	tb := table(t)
	cases := map[string]string{
		"claude-opus-5-5":             "claude-opus-5-5",
		"claude-haiku-4.5":            "claude-haiku-4-5", // Copilot spelling
		"anthropic/claude-sonnet-4.5": "claude-sonnet-4-5",
		"claude-sonnet-4-5-20250929":  "claude-sonnet-4-5-20250929",
		"gpt-5.4":                     "gpt-5.4",
		"gpt-5.3-codex":               "gpt-5.3-codex",
		"gemini-3-pro-preview":        "gemini-3-pro-preview", // override
		"gemini-2.5-pro":              "gemini-2.5-pro",
		"gemini-3.1-pro":              "gemini-3.1-pro-preview", // Antigravity spelling
		"gemini-3.8-flash-high":       "gemini-3.8-flash",
		"grok-build-latest":           "grok-build-latest",
		"claude-opus-4-8[1m]":         "claude-opus-4-8",
		"definitely-not-a-model":      "",
	}
	for in, want := range cases {
		if got := tb.Resolve(in); got != want {
			t.Errorf("Resolve(%q) = %q, want %q", in, got, want)
		}
	}
	// Prefix fallback must respect version boundaries.
	if got := tb.Resolve("gpt-5.4-2099-01-01"); got != "gpt-5.4" {
		t.Errorf("dated variant resolved to %q", got)
	}
}

func TestCostOpus55(t *testing.T) {
	tb := table(t)
	u := collect.Usage{Model: "claude-opus-5-5", Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite5m: 1_000_000, CacheWrite1h: 1_000_000}
	// $4 in + $20 out + $0.20 read + $5 5m write + $8 1h write
	if c := tb.Of(u); !c.Priced || !near(c.USD, 4+20+0.2+5+8) {
		t.Fatalf("got %+v", c)
	}
	u.Fast = true
	if c := tb.Of(u); !strings.HasSuffix(c.Key, "-fast") || !near(c.USD, 2*(4+20+0.2+5+8)) {
		t.Fatalf("fast: got %+v", c)
	}
	u.Fast, u.GeoUS = false, true
	if c := tb.Of(u); !near(c.USD, 1.1*(4+20+0.2+5+8)) {
		t.Fatalf("geo: got %+v", c)
	}
}

func TestLongContextTierOnlyPerRequest(t *testing.T) {
	tb := table(t)
	u := collect.Usage{Model: "gpt-5.4", Input: 300_000, Output: 1_000_000}
	// >272k prompt: $5 in, $22.5 out per 1M.
	if c := tb.Of(u); !near(c.USD, 0.3*5+22.5) {
		t.Fatalf("tiered: %+v", c)
	}
	u.Requests = 10 // aggregated record: base prices
	if c := tb.Of(u); !near(c.USD, 0.3*2.5+15) {
		t.Fatalf("aggregated: %+v", c)
	}
}

func TestHaiku55LongContextOneHourWrite(t *testing.T) {
	tb := table(t)
	// 150k prompt: over Haiku 5.5's 100k line, so $0.50 in and $1 per 1M
	// for 1-hour cache writes.
	u := collect.Usage{Model: "claude-haiku-5-5", Input: 50_000, CacheWrite1h: 100_000}
	if c := tb.Of(u); !near(c.USD, 0.05*0.5+0.1*1) {
		t.Fatalf("tiered: %+v", c)
	}
	u.CacheWrite1h = 10_000 // 60k prompt: base prices
	if c := tb.Of(u); !near(c.USD, 0.05*0.1+0.01*0.2) {
		t.Fatalf("base: %+v", c)
	}
}

func TestLocalAndLoggedFallback(t *testing.T) {
	tb := table(t)
	if c := tb.Of(collect.Usage{Model: "gemma4:e4b", Provider: "ollama", Input: 1e6}); !c.Priced || c.USD != 0 {
		t.Fatalf("local: %+v", c)
	}
	if c := tb.Of(collect.Usage{Model: "mystery", Input: 1e6, LoggedCost: 1.23}); !c.Logged || c.USD != 1.23 {
		t.Fatalf("logged: %+v", c)
	}
	if c := tb.Of(collect.Usage{Model: "mystery", Input: 1e6}); c.Priced {
		t.Fatalf("unknown should be unpriced: %+v", c)
	}
}

func TestTrim(t *testing.T) {
	src := `{
	 "claude-x": {"litellm_provider":"anthropic","mode":"chat","input_cost_per_token":1e-6,"output_cost_per_token":2e-6},
	 "openrouter/anthropic/claude-x": {"litellm_provider":"openrouter","mode":"chat","input_cost_per_token":9e-6,"output_cost_per_token":9e-6},
	 "azure_ai/claude-x-fast": {"litellm_provider":"azure_ai","mode":"chat","input_cost_per_token":2e-6,"output_cost_per_token":4e-6},
	 "text-embedding": {"litellm_provider":"openai","mode":"embedding","input_cost_per_token":1e-7},
	 "bedrock/foo": {"litellm_provider":"bedrock","mode":"chat","input_cost_per_token":1e-6},
	 "sample_spec": {"note": "not a model"}
	}`
	b, n, err := Trim(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || !strings.Contains(string(b), `"claude-x":{"input_cost_per_token":0.000001`) || !strings.Contains(string(b), "claude-x-fast") {
		t.Fatalf("n=%d %s", n, b)
	}
}

func TestTrimTieredPricing(t *testing.T) {
	src := `{
	 "dashscope/qwen3-coder-plus": {"litellm_provider":"dashscope","mode":"chat","tiered_pricing":[
	  {"range":[0,32000],"input_cost_per_token":1e-6,"output_cost_per_token":5e-6,"cache_read_input_token_cost":1e-7},
	  {"range":[32000,128000],"input_cost_per_token":1.8e-6,"output_cost_per_token":9e-6},
	  {"range":[128000,256000],"input_cost_per_token":3e-6,"output_cost_per_token":1.5e-5},
	  {"range":[256000,1000000],"input_cost_per_token":6e-6,"output_cost_per_token":6e-5}]}
	}`
	b, n, err := Trim(strings.NewReader(src))
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v %s", n, err, b)
	}
	extra := filepath.Join(t.TempDir(), "p.json")
	if err := os.WriteFile(extra, b, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	tb, err := Load(extra)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		in   int64
		want float64
	}{
		{10_000, 0.01*1 + 0.001*5},
		{50_000, 0.05*1.8 + 0.001*9},
		{200_000, 0.2*3 + 0.001*15},
		{300_000, 0.3*6 + 0.001*60},
	} {
		got := tb.Of(collect.Usage{Model: "qwen3-coder-plus", Input: c.in, Output: 1_000, Requests: 1})
		if !got.Priced || !near(got.USD, c.want) {
			t.Fatalf("input %d: %+v, want %v", c.in, got, c.want)
		}
	}
}

func TestReviewRegressions(t *testing.T) {
	tb := table(t)
	// H1: session/turn totals never get long-context prices.
	agg := collect.Usage{Model: "gpt-5.4", Input: 5_000_000, Output: 100_000, Aggregate: true}
	if c := tb.Of(agg); !near(c.USD, 5*2.5+0.1*15) {
		t.Fatalf("aggregate priced with tier: %+v", c)
	}
	// H2: prefix fallback must not map a newer or cheaper variant to its parent.
	for _, m := range []string{"x-ai/grok-4.1-fast", "grok-4-fast-reasoning-9", "grok-4.99", "gpt-5.4-mini-2099", "gemini-2.5-flash-lite-9"} {
		if k := tb.Resolve(m); k != "" && !strings.HasPrefix(m[strings.LastIndex(m, "/")+1:], k) {
			t.Errorf("%s resolved to unrelated %q", m, k)
		} else if k == "grok-4" || k == "grok-4.3" || k == "gpt-5.4" || k == "gemini-2.5-flash" {
			t.Errorf("%s resolved to parent %q", m, k)
		}
	}
	// L2: provider spelled into the model id counts as local.
	if c := tb.Of(collect.Usage{Model: "ollama_chat/deepseek-r1:14b", Input: 1e6}); c.Key != "local" {
		t.Errorf("ollama via aider: %+v", c)
	}
	// L1: fast with no fast price is flagged.
	if c := tb.Of(collect.Usage{Model: "claude-opus-4-6", Output: 1, Fast: true}); !c.FastUnpriced {
		t.Errorf("fast without fast price not flagged: %+v", c)
	}
}

func TestKimiForCodingDatedAlias(t *testing.T) {
	tb := table(t)
	cut := time.UnixMilli(1776698890072)
	if c := tb.Of(collect.Usage{Model: "kimi-for-coding", Time: cut.Add(-time.Millisecond), Input: 1e6}); c.Key != "kimi-k2.5" {
		t.Errorf("before cutover: %+v", c)
	}
	if c := tb.Of(collect.Usage{Model: "kimi-code/kimi-for-coding", Time: cut, Input: 1e6}); c.Key != "kimi-k2.6" || !near(c.USD, 0.95) {
		t.Errorf("at cutover: %+v", c)
	}
}

func TestGeminiFlash2026Price(t *testing.T) {
	tb := table(t)
	before := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
	// Each year keeps its own price whatever the main table says.
	for _, main := range []float64{7.5e-7, 1.5e-6} {
		tb.Models["gemini-3.8-flash"] = Price{"input_cost_per_token": main}
		if c := tb.Of(collect.Usage{Model: "gemini-3.8-flash", Time: before, Input: 1e6}); c.Key != "gemini-3.8-flash@2026" || !near(c.USD, 0.75) {
			t.Errorf("2026 (main %v): %+v", main, c)
		}
		if c := tb.Of(collect.Usage{Model: "gemini-3.8-flash", Time: gemini2027, Input: 1e6}); c.Key != "gemini-3.8-flash@2027" || !near(c.USD, 1.5) {
			t.Errorf("2027 (main %v): %+v", main, c)
		}
	}
	if c := tb.Of(collect.Usage{Model: "gemini-3.6-flash", Time: gemini2027, Input: 1e6, Output: 1e6}); c.Key != "gemini-3.6-flash@2027" || !near(c.USD, 1.5+7.5) {
		t.Errorf("3.6 in 2027: %+v", c)
	}
	if c := tb.Of(collect.Usage{Model: "google/gemini-3.6-flash", Time: before, Input: 1e6}); c.Key != "gemini-3.6-flash@2026" {
		t.Errorf("3.6 with provider prefix: %+v", c)
	}
}

func TestExtraPricesMergePerField(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("HOME", dir)
	f := dir + "/p.json"
	if err := os.WriteFile(f, []byte(`{"models":{"claude-opus-5-5":{"input_cost_per_token":1e-6}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	tb, err := Load(f)
	if err != nil {
		t.Fatal(err)
	}
	p := tb.Models["claude-opus-5-5"]
	if p["input_cost_per_token"] != 1e-6 || p["output_cost_per_token"] != 2e-5 {
		t.Fatalf("not merged: %v", p)
	}
}
