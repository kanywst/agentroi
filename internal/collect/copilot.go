package collect

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// copilotCLI reads GitHub Copilot CLI: ~/.copilot/session-state/<id>/events.jsonl.
// Token usage is only written in session.shutdown events (data.modelMetrics),
// one per process run; a resumed session writes a second shutdown covering
// just the resumed run (verified: request counts match the turns since
// resume), so every shutdown is summed. inputTokens is the API's prompt_tokens,
// so it includes cacheReadTokens (cached_tokens); Copilot CLI 1.0.19 emits
// cacheWriteTokens as a constant 0 on every path, so subtracting it is a no-op
// today and stays correct if a later version starts filling it in.
// Sessions killed without a clean shutdown have no usage on disk.
type copilotCLI struct{}

func (copilotCLI) Name() string    { return "copilot-cli" }
func (copilotCLI) Display() string { return "GitHub Copilot CLI" }

func (copilotCLI) home(o Options) string {
	if h := os.Getenv("COPILOT_HOME"); h != "" {
		return h
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" && exists(filepath.Join(x, ".copilot")) {
		return filepath.Join(x, ".copilot")
	}
	return filepath.Join(o.Home, ".copilot")
}

func (c copilotCLI) Paths(o Options) []string {
	return existing(filepath.Join(c.home(o), "session-state"))
}

type copilotEvent struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Data      struct {
		TotalPremiumRequests float64 `json:"totalPremiumRequests"`
		ModelMetrics         map[string]struct {
			Requests struct {
				Count int64   `json:"count"`
				Cost  float64 `json:"cost"` // premium requests consumed
			} `json:"requests"`
			Usage struct {
				Input      int64 `json:"inputTokens"`
				Output     int64 `json:"outputTokens"`
				CacheRead  int64 `json:"cacheReadTokens"`
				CacheWrite int64 `json:"cacheWriteTokens"`
			} `json:"usage"`
		} `json:"modelMetrics"`
	} `json:"data"`
}

type copilotReceipt struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Data      struct {
		Usage struct {
			Model      string `json:"model"`
			Input      int64  `json:"inputTokens"`
			Output     int64  `json:"outputTokens"`
			CacheRead  int64  `json:"cacheReadTokens"`
			CacheWrite int64  `json:"cacheWriteTokens"`
			Reasoning  int64  `json:"reasoningTokens"`
		} `json:"usage"`
		Accounting struct {
			SourceSessionID string `json:"sourceSessionId"`
			Sequence        int64  `json:"sequence"`
		} `json:"accounting"`
		CopilotUsage struct {
			TotalNanoAiu float64 `json:"totalNanoAiu"`
		} `json:"copilotUsage"`
	} `json:"data"`
}

func (c copilotCLI) Collect(o Options) ([]Usage, error) {
	var out []Usage
	seenReceipt := map[string]bool{}
	for _, root := range c.Paths(o) {
		files := walk(root, func(_, base string) bool { return strings.HasSuffix(base, ".jsonl") })
		for _, f := range files {
			if !o.modifiedSince(f) {
				continue
			}
			session := filepath.Base(filepath.Dir(f))
			hasReceipt := false
			_ = eachLine(f, func(line []byte) {
				// Newer CLIs write one session.usage_record per call. Once a
				// session has receipts, its shutdown totals double count them.
				if bytes.Contains(line, []byte(`"session.usage_record"`)) {
					var r copilotReceipt
					if json.Unmarshal(line, &r) != nil || r.Type != "session.usage_record" {
						return
					}
					hasReceipt = true
					key := r.Data.Accounting.SourceSessionID + "|" + strconv.FormatInt(r.Data.Accounting.Sequence, 10)
					if r.Data.Accounting.SourceSessionID == "" || r.Data.Accounting.Sequence <= 0 {
						key = session + "|" + r.ID
					}
					if seenReceipt[key] {
						return
					}
					seenReceipt[key] = true
					t := parseTime(r.Timestamp)
					if !o.in(t) {
						return
					}
					u := r.Data.Usage
					cr, cw := nonNeg(u.CacheRead), nonNeg(u.CacheWrite)
					out = append(out, Usage{
						Agent: c.Name(), Model: u.Model, Time: t,
						Input: nonNeg(u.Input - cr - cw), CacheRead: cr, CacheWrite5m: cw,
						Output: nonNeg(u.Output), Reasoning: nonNeg(u.Reasoning),
						LoggedCost: r.Data.CopilotUsage.TotalNanoAiu / 1e9 * 0.01,
						Session:    session, Requests: 1,
					})
					return
				}
				if hasReceipt || !bytes.Contains(line, []byte(`"session.shutdown"`)) {
					return
				}
				var e copilotEvent
				if json.Unmarshal(line, &e) != nil || e.Type != "session.shutdown" {
					return
				}
				t := parseTime(e.Timestamp)
				if !o.in(t) {
					return
				}
				for model, mm := range e.Data.ModelMetrics {
					cr := nonNeg(mm.Usage.CacheRead)
					out = append(out, Usage{
						Agent:        c.Name(),
						Model:        model,
						Time:         t,
						Input:        nonNeg(mm.Usage.Input - cr - mm.Usage.CacheWrite),
						CacheRead:    cr,
						CacheWrite5m: nonNeg(mm.Usage.CacheWrite),
						Output:       nonNeg(mm.Usage.Output),
						Session:      session,
						Requests:     mm.Requests.Count,
						Aggregate:    mm.Requests.Count != 1,
						Premium:      mm.Requests.Cost,
					})
				}
			})
		}
	}
	return out, nil
}
