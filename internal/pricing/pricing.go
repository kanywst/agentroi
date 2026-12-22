// Package pricing prices token usage at pay-as-you-go API list rates, from a
// trimmed snapshot of LiteLLM's price table (embedded) plus local overrides.
package pricing

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kanywst/agentroi/internal/collect"
)

//go:embed prices.json
var embedded []byte

//go:embed overrides.json
var overrides []byte

// Price is a per-token USD price set for one model.
type Price map[string]float64

func (p Price) get(field string, tier int64) float64 {
	if tier > 0 {
		if v, ok := p[field+"_above_"+tierName(tier)+"_tokens"]; ok {
			return v
		}
	}
	return p[field]
}

func tierName(t int64) string {
	return map[int64]string{32_000: "32k", 100_000: "100k", 128_000: "128k", 200_000: "200k", 256_000: "256k", 272_000: "272k"}[t]
}

var tierSizes = []int64{272_000, 256_000, 200_000, 128_000, 100_000, 32_000}

// Table resolves model names to prices.
type Table struct {
	Models    map[string]Price
	Generated string
	Source    string
	names     []string // sorted by length desc, for prefix fallback
	cache     map[string]string
}

type file struct {
	Generated string                     `json:"_generated"`
	Source    string                     `json:"_source"`
	Models    map[string]json.RawMessage `json:"models"`
}

func parse(b []byte, into map[string]Price, merge bool) (file, error) {
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return f, err
	}
	for k, raw := range f.Models {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		p := Price{}
		for f, v := range m {
			if x, ok := v.(float64); ok {
				p[f] = x
			}
		}
		k = strings.ToLower(k)
		if cur, ok := into[k]; ok && merge {
			for f, v := range p {
				cur[f] = v
			}
			continue
		}
		into[k] = p
	}
	return f, nil
}

// CachePath is where `prices update` stores a fresher LiteLLM snapshot.
func CachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "agentroi", "prices.json")
}

// Load builds the table: embedded snapshot, then a cached refresh if one
// exists, then overrides, then the user's own file (extra may be "").
func Load(extra string) (*Table, error) {
	t := &Table{Models: map[string]Price{}, cache: map[string]string{}}
	f, err := parse(embedded, t.Models, false)
	if err != nil {
		return nil, err
	}
	t.Generated, t.Source = f.Generated, "embedded LiteLLM snapshot"
	if p := CachePath(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			if f, err := parse(b, t.Models, false); err == nil {
				t.Generated, t.Source = f.Generated, "cached LiteLLM snapshot ("+p+")"
			}
		}
	}
	if _, err := parse(overrides, t.Models, true); err != nil {
		return nil, err
	}
	if extra != "" {
		b, err := os.ReadFile(extra)
		if err != nil {
			return nil, err
		}
		if _, err := parse(b, t.Models, true); err != nil {
			return nil, err
		}
	}
	for k := range t.Models {
		t.names = append(t.names, k)
	}
	sort.Slice(t.names, func(i, j int) bool {
		if len(t.names[i]) != len(t.names[j]) {
			return len(t.names[i]) > len(t.names[j])
		}
		return t.names[i] < t.names[j]
	})
	return t, nil
}

var (
	reDate      = regexp.MustCompile(`[-@](20\d{6}|\d{4}-\d{2}-\d{2})$`)
	reClaudeDot = regexp.MustCompile(`^(claude-(?:opus|sonnet|haiku|fable|mythos)-\d+)\.(\d+)`)
	reSuffix    = regexp.MustCompile(`(-1m(-internal)?|-thinking|-high|-medium|-low|-xhigh|-minimal|-latest|:free|-build|\[1m\])$`)
)

// local providers are free to run: their tokens have no API-equivalent price.
var localProviders = map[string]bool{"ollama": true, "lmstudio": true, "llama.cpp": true, "llamacpp": true, "local": true, "mlx": true, "ollama_chat": true, "lm_studio": true}

// IsLocal reports whether usage ran on a local model.
func IsLocal(u collect.Usage) bool {
	if localProviders[strings.ToLower(u.Provider)] {
		return true
	}
	// Routers like aider/litellm spell the provider into the model id.
	if p, _, ok := strings.Cut(u.Model, "/"); ok {
		return localProviders[strings.ToLower(p)]
	}
	return false
}

// A prefix match must not cross into a different model: a newer version
// (grok-4 vs grok-4.8) or a cheaper variant (grok-4 vs grok-4-fast).
var reOtherModel = regexp.MustCompile(`^(\d{1,2}(\D|$)|(fast|mini|nano|lite|flash|small|tiny|micro|turbo|air|light)(\W|$))`)

func candidates(model string) []string {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	out := []string{m}
	add := func(s string) {
		for _, x := range out {
			if x == s {
				return
			}
		}
		out = append(out, s)
	}
	base := m
	for {
		n := reSuffix.ReplaceAllString(reDate.ReplaceAllString(base, ""), "")
		if n == base {
			break
		}
		base = n
	}
	add(base)
	// Copilot and some routers write claude-haiku-4.5; Anthropic uses 4-5.
	if reClaudeDot.MatchString(base) {
		add(reClaudeDot.ReplaceAllString(base, "$1-$2"))
	}
	// Older Anthropic order: claude-3-5-sonnet / claude-3.7-sonnet.
	add(strings.ReplaceAll(base, ".", "-"))
	add(strings.TrimSuffix(base, "-preview"))
	// Antigravity names Gemini models without the -preview the price list
	// still carries (gemini-3.1-pro vs gemini-3.1-pro-preview).
	if !strings.HasSuffix(base, "-preview") {
		add(base + "-preview")
	}
	return out
}

// datedAliases are model names priced differently over time: plan names
// that stand for different models (Kimi Code's kimi-for-coding moved from
// K2.5 to K2.6 at 2026-04-20T15:28:10.072Z, the cutover ccusage uses too),
// and models with a known price change. Gemini 3.6 and 3.8 Flash double on
// 2027-01-01; both prices are kept in overrides.json under name@2026 and
// name@2027, so December usage keeps its December price once LiteLLM moves
// on, and January usage gets the new price before LiteLLM does. Google gives
// a date, not a time: the step is at 00:00 UTC.
var datedAliases = map[string][]struct {
	from time.Time
	key  string
}{
	"kimi-for-coding": {
		{time.Time{}, "kimi-k2.5"},
		{time.UnixMilli(1776698890072), "kimi-k2.6"},
	},
	"gemini-3.6-flash": {
		{time.Time{}, "gemini-3.6-flash@2026"},
		{gemini2027, "gemini-3.6-flash@2027"},
	},
	"gemini-3.8-flash": {
		{time.Time{}, "gemini-3.8-flash@2026"},
		{gemini2027, "gemini-3.8-flash@2027"},
	},
}

var gemini2027 = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

// resolveAt is Resolve plus the dated aliases.
func (t *Table) resolveAt(model string, at time.Time) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	if steps, ok := datedAliases[m]; ok {
		key := ""
		for _, s := range steps {
			if !at.Before(s.from) {
				key = s.key
			}
		}
		if _, ok := t.Models[key]; ok {
			return key
		}
	}
	return t.Resolve(model)
}

// Resolve returns the table key for a model, or "".
func (t *Table) Resolve(model string) string {
	if k, ok := t.cache[model]; ok {
		return k
	}
	k := t.resolve(model)
	t.cache[model] = k
	return k
}

func (t *Table) resolve(model string) string {
	cands := candidates(model)
	for _, c := range cands {
		if _, ok := t.Models[c]; ok {
			return c
		}
	}
	// Longest known name that the model starts with (e.g. a dated or
	// suffixed variant of a priced model). Require a separator after the
	// match so "gpt-5" does not swallow "gpt-5.4".
	for _, c := range cands {
		for _, n := range t.names {
			if len(n) >= 6 && strings.HasPrefix(c, n) && len(c) > len(n)+1 && (c[len(n)] == '-' || c[len(n)] == ':') {
				if reOtherModel.MatchString(c[len(n)+1:]) {
					continue
				}
				return n
			}
		}
	}
	return ""
}

// Cost is the API-equivalent price of one usage record.
type Cost struct {
	USD    float64
	Priced bool   // a price was found (or the model is local and free)
	Key    string // table key used
	Logged bool   // fell back to the agent's own logged cost
	// FastUnpriced: fast mode was used but no fast price is known, so the
	// standard price was applied (an underestimate).
	FastUnpriced bool
}

// Of prices u. Tiered (long-context) prices apply only to records that stand
// for a single request; aggregated records (Copilot shutdown totals, Droid
// sessions) are priced at base rates.
func (t *Table) Of(u collect.Usage) Cost {
	if IsLocal(u) {
		return Cost{Priced: true, Key: "local"}
	}
	key := t.resolveAt(u.Model, u.Time)
	fastMissing := false
	if u.Fast && key != "" {
		if _, ok := t.Models[key+"-fast"]; ok {
			key += "-fast"
		} else {
			fastMissing = true
		}
	}
	p, ok := t.Models[key]
	if !ok {
		if u.LoggedCost > 0 {
			return Cost{USD: u.LoggedCost, Priced: true, Logged: true}
		}
		return Cost{}
	}
	var tier int64
	if !u.Aggregate && u.Requests <= 1 {
		prompt := u.Input + u.CacheRead + u.CacheWrite5m + u.CacheWrite1h
		for _, s := range tierSizes {
			if prompt > s {
				if _, ok := p["input_cost_per_token_above_"+tierName(s)+"_tokens"]; ok {
					tier = s
					break
				}
			}
		}
	}
	in := p.get("input_cost_per_token", tier)
	cw5 := p.get("cache_creation_input_token_cost", tier)
	if cw5 == 0 {
		cw5 = in * 1.25
	}
	cw1h := p["cache_creation_input_token_cost_above_1hr"]
	if cw1h == 0 {
		cw1h = in * 2
	} else if base := p["input_cost_per_token"]; tier > 0 && base > 0 {
		// LiteLLM has no long-context 1-hour write price; it moves with
		// input (Haiku 5.5 over 100k: $1 instead of $0.20 per 1M).
		cw1h *= in / base
	}
	cr := p.get("cache_read_input_token_cost", tier)
	if cr == 0 && u.CacheRead > 0 {
		cr = in // no cache discount published
	}
	usd := float64(u.Input)*in +
		float64(u.Output)*p.get("output_cost_per_token", tier) +
		float64(u.CacheRead)*cr +
		float64(u.CacheWrite5m)*cw5 +
		float64(u.CacheWrite1h)*cw1h
	if u.GeoUS {
		usd *= 1.1
	}
	return Cost{USD: usd, Priced: true, Key: key, FastUnpriced: fastMissing}
}
