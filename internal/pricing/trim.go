package pricing

import (
	"encoding/json"
	"io"
	"sort"
	"strings"
	"time"
)

// LiteLLMURL is the upstream price table.
const LiteLLMURL = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"

// Providers whose keys we keep, ranked: when two entries normalize to the
// same bare model name, the lower rank (first-party API) wins.
var providerRank = map[string]int{
	"anthropic": 0, "openai": 0, "gemini": 0, "xai": 0, "deepseek": 0, "mistral": 0,
	"moonshot": 0, "zai": 0, "dashscope": 1, "vertex_ai-language-models": 1,
	"azure_ai": 2, "openrouter": 3,
}

var trimFields = []string{
	"input_cost_per_token", "output_cost_per_token",
	"cache_read_input_token_cost", "cache_creation_input_token_cost",
	"cache_creation_input_token_cost_above_1hr",
}

var tierFields = []string{"input_cost_per_token", "output_cost_per_token", "cache_read_input_token_cost", "cache_creation_input_token_cost"}

// Trim reduces LiteLLM's full table to chat models of the providers coding
// agents use, keyed by bare lowercase model name, and returns the JSON
// document Load understands.
func Trim(r io.Reader) ([]byte, int, error) {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, 0, err
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	type entry struct {
		rank int
		p    map[string]float64
	}
	res := map[string]entry{}
	for _, k := range keys {
		var v map[string]any
		if json.Unmarshal(raw[k], &v) != nil {
			continue
		}
		prov, _ := v["litellm_provider"].(string)
		rank, ok := providerRank[prov]
		if !ok {
			continue
		}
		if mode, _ := v["mode"].(string); mode != "chat" && mode != "responses" {
			continue
		}
		p := map[string]float64{}
		for _, f := range trimFields {
			if x, ok := v[f].(float64); ok && x > 0 {
				p[f] = x
			}
		}
		for _, t := range []string{"100k", "128k", "200k", "256k", "272k"} {
			for _, f := range tierFields {
				if x, ok := v[f+"_above_"+t+"_tokens"].(float64); ok && x > 0 {
					p[f+"_above_"+t+"_tokens"] = x
				}
			}
		}
		if p["input_cost_per_token"] == 0 && p["output_cost_per_token"] == 0 {
			continue
		}
		name := strings.ToLower(k)
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		if cur, ok := res[name]; ok && cur.rank <= rank {
			continue
		}
		res[name] = entry{rank, p}
	}
	models := make(map[string]map[string]float64, len(res))
	for k, e := range res {
		models[k] = e.p
	}
	b, err := json.Marshal(map[string]any{
		"_source":    LiteLLMURL,
		"_generated": time.Now().UTC().Format("2006-01-02"),
		"models":     models,
	})
	return b, len(models), err
}
