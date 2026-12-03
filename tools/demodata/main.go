// Command demodata writes synthetic agent logs under a fake home directory,
// for the README demo (demo/demo.tape). Times are relative to now, so the
// default 30-day report always has data.
//
//	go run ./tools/demodata /tmp/agentroi-demo
package main

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: demodata DIR")
		os.Exit(2)
	}
	home := os.Args[1]
	rng := rand.New(rand.NewPCG(1, 2))
	now := time.Now().UTC()
	ago := func(maxDays int) string {
		return now.Add(-time.Duration(rng.IntN(maxDays*24*60)) * time.Minute).Format(time.RFC3339)
	}

	var lines []any
	models := []string{"claude-opus-5-5", "claude-opus-5-5", "claude-opus-5-5", "claude-sonnet-5-5", "claude-sonnet-5-5", "claude-haiku-5-5"}
	for i := range 9000 {
		lines = append(lines, map[string]any{
			"type": "assistant", "timestamp": ago(29), "requestId": fmt.Sprintf("req_%d", i), "sessionId": fmt.Sprintf("s%d", i/300),
			"message": map[string]any{"id": fmt.Sprintf("msg_%d", i), "model": models[rng.IntN(len(models))], "usage": map[string]any{
				"input_tokens": 20, "cache_creation_input_tokens": 6000, "cache_read_input_tokens": 110000, "output_tokens": 900,
				"cache_creation": map[string]any{"ephemeral_5m_input_tokens": 0, "ephemeral_1h_input_tokens": 6000},
			}},
		})
	}
	writeJSONL(filepath.Join(home, ".claude/projects/demo/session.jsonl"), lines)

	lines = []any{map[string]any{"timestamp": ago(25), "type": "turn_context", "payload": map[string]any{"model": "gpt-6.2-sol"}}}
	total := 0
	for range 1500 {
		total += 60000
		u := func(in int) map[string]any {
			return map[string]any{"input_tokens": in, "cached_input_tokens": in * 4 / 5, "output_tokens": 1500, "reasoning_output_tokens": 300, "total_tokens": in + 1500}
		}
		lines = append(lines, map[string]any{"timestamp": ago(20), "type": "event_msg", "payload": map[string]any{
			"type": "token_count", "info": map[string]any{"total_token_usage": u(total), "last_token_usage": u(60000)},
			"rate_limits": map[string]any{"plan_type": "plus"},
		}})
	}
	writeJSONL(filepath.Join(home, ".codex/sessions/demo/rollout-demo.jsonl"), lines)

	writeJSONL(filepath.Join(home, ".copilot/session-state/demo/events.jsonl"), []any{map[string]any{
		"type": "session.shutdown", "timestamp": ago(10), "data": map[string]any{"modelMetrics": map[string]any{
			"claude-sonnet-4.6": map[string]any{"requests": map[string]any{"count": 400, "cost": 400},
				"usage": map[string]any{"inputTokens": 30_000_000, "outputTokens": 400_000, "cacheReadTokens": 26_000_000, "cacheWriteTokens": 0}},
		}},
	}})
}

func writeJSONL(path string, lines []any) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		panic(err)
	}
	f, err := os.Create(path)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, l := range lines {
		if err := enc.Encode(l); err != nil {
			panic(err)
		}
	}
}
