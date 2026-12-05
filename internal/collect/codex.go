package collect

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// codex reads OpenAI Codex CLI rollouts: $CODEX_HOME/sessions/YYYY/MM/DD/rollout-*.jsonl
// (plus archived_sessions). Usage comes from event_msg/token_count events;
// last_token_usage is the per-turn delta, total_token_usage is cumulative.
// Codex re-emits the same token_count (identical totals) after some events,
// so an event whose cumulative total did not move is skipped.
// input_tokens includes cached_input_tokens; output_tokens includes
// reasoning_output_tokens.
type codex struct{}

func (codex) Name() string    { return "codex" }
func (codex) Display() string { return "Codex CLI" }

func (codex) home(o Options) string {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return h
	}
	return filepath.Join(o.Home, ".codex")
}

func (c codex) Paths(o Options) []string {
	h := c.home(o)
	return existing(filepath.Join(h, "sessions"), filepath.Join(h, "archived_sessions"))
}

type codexTok struct {
	Input     int64 `json:"input_tokens"`
	Cached    int64 `json:"cached_input_tokens"`
	Output    int64 `json:"output_tokens"`
	Reasoning int64 `json:"reasoning_output_tokens"`
	Total     int64 `json:"total_tokens"`
}

func (t codexTok) sub(p codexTok) codexTok {
	return codexTok{t.Input - p.Input, t.Cached - p.Cached, t.Output - p.Output, t.Reasoning - p.Reasoning, t.Total - p.Total}
}

type codexLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexPayload struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	// Set on rollouts created by forking another session. The fork's file
	// replays the parent's history first; only events after the fork's own
	// start belong to it.
	ForkedFrom string `json:"forked_from_id"`
	Started    string `json:"timestamp"`
	Model      string `json:"model"`
	Info       *struct {
		Total *codexTok `json:"total_token_usage"`
		Last  *codexTok `json:"last_token_usage"`
	} `json:"info"`
	RateLimits *struct {
		PlanType  string          `json:"plan_type"`
		Primary   *codexRateLimit `json:"primary"`
		Secondary *codexRateLimit `json:"secondary"`
	} `json:"rate_limits"`
}

// codexRateLimit is one usage-limit window as Codex logs it.
type codexRateLimit struct {
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes int64   `json:"window_minutes"`
	ResetsAt      int64   `json:"resets_at"` // unix seconds
}

var (
	bTokenCount  = []byte(`"token_count"`)
	bTurnContext = []byte(`"turn_context"`)
	bSessionMeta = []byte(`"session_meta"`)
)

// CodexPlan is the most recent plan_type Codex reported (e.g. "plus", "pro", "free").
var CodexPlan string

func (c codex) Collect(o Options) ([]Usage, error) {
	var out []Usage
	seen := map[string]bool{}
	var latestPlanTime string
	for _, root := range c.Paths(o) {
		files := walk(root, func(_, base string) bool { return strings.HasSuffix(base, ".jsonl") })
		for _, f := range files {
			if !o.modifiedSince(f) {
				continue
			}
			session := strings.TrimSuffix(filepath.Base(f), ".jsonl")
			model := ""
			var forkStart time.Time
			var prev codexTok
			_ = eachLine(f, func(line []byte) {
				isTok := bytes.Contains(line, bTokenCount)
				if !isTok && !bytes.Contains(line, bTurnContext) && !bytes.Contains(line, bSessionMeta) {
					return
				}
				var l codexLine
				if json.Unmarshal(line, &l) != nil {
					return
				}
				var p codexPayload
				if json.Unmarshal(l.Payload, &p) != nil {
					return
				}
				switch {
				case l.Type == "session_meta":
					if p.ID != "" {
						session = p.ID
					}
					if p.ForkedFrom != "" && forkStart.IsZero() {
						forkStart = parseTime(p.Started)
						if forkStart.IsZero() {
							forkStart = parseTime(l.Timestamp)
						}
					}
					if p.Model != "" {
						model = p.Model
					}
					return
				case l.Type == "turn_context":
					if p.Model != "" {
						model = p.Model
					}
					return
				case l.Type == "event_msg" && p.Type == "token_count":
				default:
					return
				}
				if p.RateLimits != nil && p.RateLimits.PlanType != "" && l.Timestamp > latestPlanTime {
					latestPlanTime, CodexPlan = l.Timestamp, p.RateLimits.PlanType
				}
				if p.RateLimits != nil {
					if t := parseTime(l.Timestamp); o.in(t) && (forkStart.IsZero() || !t.Before(forkStart)) {
						for _, rl := range []*codexRateLimit{p.RateLimits.Primary, p.RateLimits.Secondary} {
							if rl == nil || rl.WindowMinutes <= 0 {
								continue
							}
							key := session + "|q|" + strconv.FormatInt(rl.WindowMinutes, 10) + "|" +
								strconv.FormatFloat(rl.UsedPercent, 'f', -1, 64) + "|" + strconv.FormatInt(rl.ResetsAt, 10)
							if seen[key] {
								continue
							}
							seen[key] = true
							addQuota(Quota{Agent: c.Name(), Window: time.Duration(rl.WindowMinutes) * time.Minute,
								UsedPct: rl.UsedPercent, ResetsAt: unixMilli(rl.ResetsAt), At: t})
						}
					}
				}
				if p.Info == nil {
					return
				}
				var d codexTok
				switch {
				case p.Info.Total != nil && p.Info.Total.Total == prev.Total && prev.Total != 0:
					return // duplicate emission
				case p.Info.Last != nil:
					d = *p.Info.Last
				case p.Info.Total != nil:
					d = p.Info.Total.sub(prev)
				default:
					return
				}
				if p.Info.Total != nil {
					prev = *p.Info.Total
				}
				t := parseTime(l.Timestamp)
				if !forkStart.IsZero() && t.Before(forkStart) {
					return // parent history replayed into the fork
				}
				if !o.in(t) {
					return
				}
				// The cumulative total is unique per real event within a
				// session; it catches the same rollout present in both
				// sessions/ and archived_sessions/.
				key := session + "|" + l.Timestamp
				if p.Info.Total != nil {
					key = session + "|" + strconv.FormatInt(p.Info.Total.Total, 10)
				}
				if seen[key] {
					return
				}
				seen[key] = true
				cached := nonNeg(d.Cached)
				m := model
				if m == "" {
					m = "gpt-5"
				}
				out = append(out, Usage{
					Agent:     c.Name(),
					Model:     m,
					Provider:  "openai",
					Time:      t,
					Input:     nonNeg(d.Input - cached),
					CacheRead: cached,
					Output:    nonNeg(d.Output),
					Reasoning: nonNeg(d.Reasoning),
					Session:   session,
				})
			})
		}
	}
	return out, nil
}
