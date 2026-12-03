package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// End to end: a Claude transcript plus `agentroi set` gives a return.
func TestRunEndToEnd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	for _, k := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "COPILOT_HOME", "OPENCODE_DATA_DIR", "XDG_DATA_HOME", "QWEN_DATA_DIR", "GROK_HOME", "DROID_SESSIONS_DIR", "GOOSE_PATH_ROOT", "AIDER_ANALYTICS_LOG"} {
		t.Setenv(k, "")
	}
	ts := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	line := `{"type":"assistant","timestamp":"` + ts + `","requestId":"r","sessionId":"s","message":{"id":"m","model":"claude-opus-5-5","usage":{"input_tokens":1000000,"output_tokens":1000000}}}` + "\n"
	p := filepath.Join(home, ".claude", "projects", "x", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := run([]string{"set", "claude=pro"}, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run([]string{"--json", "--days", "30"}, &out); err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Return     float64 `json:"return"`
		TotalFee   float64 `json:"total_fee_usd_per_month"`
		TotalValue float64 `json:"total_value_usd_per_month"`
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	// $24 over 30 days, paced to 30.44 days, against $20.
	want := 24 * 30.44 / 30 / 20
	if rep.TotalFee != 20 || rep.Return < want-1e-6 || rep.Return > want+1e-6 {
		t.Fatalf("%+v (want return %.4f)", rep, want)
	}

	out.Reset()
	if err := run([]string{"--plan", "claude=ultra", "--no-color", "--lang", "en"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Ultra") || !strings.Contains(out.String(), "not paying off") {
		t.Fatalf("flag plan should override config:\n%s", out.String())
	}
	if err := run([]string{"--plan", "claude=gold"}, &out); err == nil {
		t.Fatal("bad plan should error")
	}
}

func TestAgentFilterDropsOtherPlans(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	var out bytes.Buffer
	if err := run([]string{"set", "claude=pro", "chatgpt=pro-200"}, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run([]string{"--json", "--agent", "claude-code"}, &out); err != nil {
		t.Fatal(err)
	}
	var rep struct {
		TotalFee float64 `json:"total_fee_usd_per_month"`
	}
	_ = json.Unmarshal(out.Bytes(), &rep)
	if rep.TotalFee != 20 {
		t.Fatalf("fee %v, want only Claude's $20", rep.TotalFee)
	}
	if err := run([]string{"--agent", "claude"}, &out); err == nil {
		t.Fatal("unknown agent id should error")
	}
}
