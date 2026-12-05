package collect

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// kimi reads Kimi CLI and Kimi Code wire logs:
// ${KIMI_DATA_DIR:-~/.kimi,~/.kimi-code}/sessions/<group>/<session>/wire.jsonl
// and, for Kimi Code, sessions/<ws>/<session>/agents/<agent>/wire.jsonl.
// Kimi CLI writes StatusUpdate messages with token_usage{input_other, output,
// input_cache_read, input_cache_creation}; Kimi Code writes usage.record lines,
// of which only usageScope "turn" counts (the "session" ones are running
// totals). input_other excludes cache in both.
type kimi struct{}

func (kimi) Name() string    { return "kimi" }
func (kimi) Display() string { return "Kimi Code" }

// envRoots splits a comma-separated directory list; empty means "use defaults".
func envRoots(name string) []string {
	var out []string
	for _, d := range strings.Split(os.Getenv(name), ",") {
		if d = strings.TrimSpace(d); d != "" {
			out = append(out, d)
		}
	}
	return out
}

func (kimi) roots(o Options) []string {
	if r := envRoots("KIMI_DATA_DIR"); len(r) > 0 {
		return r
	}
	return []string{filepath.Join(o.Home, ".kimi"), filepath.Join(o.Home, ".kimi-code")}
}

func (k kimi) Paths(o Options) []string {
	var c []string
	for _, r := range k.roots(o) {
		c = append(c, filepath.Join(r, "sessions"))
	}
	return existing(c...)
}

type kimiTokens struct {
	InputOther    int64 `json:"input_other"`
	Output        int64 `json:"output"`
	CacheRead     int64 `json:"input_cache_read"`
	CacheCreation int64 `json:"input_cache_creation"`
}

type kimiCodeTokens struct {
	InputOther    int64 `json:"inputOther"`
	Output        int64 `json:"output"`
	CacheRead     int64 `json:"inputCacheRead"`
	CacheCreation int64 `json:"inputCacheCreation"`
}

func (k kimi) Collect(o Options) ([]Usage, error) {
	var out []Usage
	seen := map[string]bool{}
	for _, root := range k.Paths(o) {
		// Kimi CLI keeps the configured model next to sessions/.
		defModel := kimiConfigModel(filepath.Join(filepath.Dir(root), "config.json"))
		for _, f := range walk(root, func(p, base string) bool {
			if base != "wire.jsonl" {
				return false
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return false
			}
			n := len(strings.Split(filepath.ToSlash(rel), "/"))
			return n == 3 || n == 5
		}) {
			if !o.modifiedSince(f) {
				continue
			}
			sessDir := filepath.Dir(f)
			if filepath.Base(filepath.Dir(sessDir)) == "agents" {
				sessDir = filepath.Dir(filepath.Dir(sessDir))
			}
			session := filepath.Base(sessDir)
			_ = eachLine(f, func(line []byte) {
				if !bytes.Contains(line, []byte(`"token_usage"`)) && !bytes.Contains(line, []byte(`"usage.record"`)) {
					return
				}
				var l struct {
					Type      string          `json:"type"`
					Model     string          `json:"model"`
					Scope     string          `json:"usageScope"`
					Time      int64           `json:"time"`
					Usage     *kimiCodeTokens `json:"usage"`
					Timestamp float64         `json:"timestamp"`
					Message   *struct {
						Type    string `json:"type"`
						Payload struct {
							MessageID string      `json:"message_id"`
							Tokens    *kimiTokens `json:"token_usage"`
						} `json:"payload"`
					} `json:"message"`
				}
				if json.Unmarshal(line, &l) != nil {
					return
				}
				var u Usage
				var msgID string
				switch {
				case l.Type == "usage.record":
					if l.Scope != "turn" || l.Usage == nil {
						return
					}
					model := strings.TrimPrefix(l.Model, "kimi-code/")
					if model == "" {
						model = "kimi-for-coding"
					}
					u = Usage{Model: model, Time: unixMilli(l.Time),
						Input: nonNeg(l.Usage.InputOther), Output: nonNeg(l.Usage.Output),
						CacheRead: nonNeg(l.Usage.CacheRead), CacheWrite5m: nonNeg(l.Usage.CacheCreation)}
				case l.Message != nil && l.Message.Type == "StatusUpdate" && l.Message.Payload.Tokens != nil:
					t := l.Message.Payload.Tokens
					var ts time.Time
					if l.Timestamp > 0 && !math.IsInf(l.Timestamp, 0) {
						ts = time.UnixMilli(int64(l.Timestamp * 1000))
					}
					u = Usage{Model: defModel, Time: ts,
						Input: nonNeg(t.InputOther), Output: nonNeg(t.Output),
						CacheRead: nonNeg(t.CacheRead), CacheWrite5m: nonNeg(t.CacheCreation)}
					msgID = l.Message.Payload.MessageID
				default:
					return
				}
				if u.Total() == 0 || !o.in(u.Time) {
					return
				}
				key := fmt.Sprintf("%s|%s|%d|%s|%d|%d|%d|%d", session, msgID, u.Time.UnixMilli(), u.Model,
					u.Input, u.Output, u.CacheRead, u.CacheWrite5m)
				if seen[key] {
					return
				}
				seen[key] = true
				u.Agent, u.Provider, u.Session = k.Name(), "moonshot", session
				out = append(out, u)
			})
		}
	}
	return out, nil
}

func kimiConfigModel(path string) string {
	if b, err := os.ReadFile(path); err == nil {
		var c struct {
			Model string `json:"model"`
		}
		if json.Unmarshal(b, &c) == nil && strings.TrimSpace(c.Model) != "" {
			return c.Model
		}
	}
	return "kimi-for-coding"
}
