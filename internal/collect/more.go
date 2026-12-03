package collect

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------- Qwen Code

// qwenCode reads ${QWEN_DATA_DIR:-~/.qwen}/projects/<p>/chats/{,archive/}*.jsonl.
// Assistant records carry Gemini-style usageMetadata: cachedContentTokenCount
// is inside promptTokenCount; thoughts are inside candidates for
// OpenAI-compatible providers and separate for Gemini-style ones, which the
// totalTokenCount tells apart.
type qwenCode struct{}

func (qwenCode) Name() string    { return "qwen-code" }
func (qwenCode) Display() string { return "Qwen Code" }

func (qwenCode) Paths(o Options) []string {
	root := os.Getenv("QWEN_DATA_DIR")
	if root == "" {
		root = filepath.Join(o.Home, ".qwen")
	}
	return existing(filepath.Join(root, "projects"))
}

func (q qwenCode) Collect(o Options) ([]Usage, error) {
	var out []Usage
	seen := map[string]bool{}
	for _, root := range q.Paths(o) {
		for _, f := range walk(root, func(p, base string) bool {
			return strings.HasSuffix(base, ".jsonl") && strings.Contains(p, "/chats/")
		}) {
			if !o.modifiedSince(f) {
				continue
			}
			_ = eachLine(f, func(line []byte) {
				if !bytes.Contains(line, []byte(`"usageMetadata"`)) {
					return
				}
				var r struct {
					UUID      string `json:"uuid"`
					Type      string `json:"type"`
					Timestamp string `json:"timestamp"`
					SessionID string `json:"sessionId"`
					Model     string `json:"model"`
					U         struct {
						Prompt     int64 `json:"promptTokenCount"`
						Candidates int64 `json:"candidatesTokenCount"`
						Thoughts   int64 `json:"thoughtsTokenCount"`
						Cached     int64 `json:"cachedContentTokenCount"`
						Total      int64 `json:"totalTokenCount"`
					} `json:"usageMetadata"`
				}
				if json.Unmarshal(line, &r) != nil || r.Type != "assistant" {
					return
				}
				t := parseTime(r.Timestamp)
				if !o.in(t) {
					return
				}
				key := r.SessionID + "|" + r.UUID + "|" + r.Timestamp
				if seen[key] {
					return
				}
				seen[key] = true
				u := r.U
				output := u.Candidates
				if output == 0 && u.Total > u.Prompt {
					output = u.Total - u.Prompt
				} else if extra := u.Total - u.Prompt - u.Candidates; extra > 0 {
					output += min(extra, u.Thoughts)
				}
				out = append(out, Usage{
					Agent: q.Name(), Model: r.Model, Provider: "qwen", Time: t,
					Input:     nonNeg(u.Prompt - u.Cached),
					CacheRead: nonNeg(u.Cached),
					Output:    nonNeg(output),
					Reasoning: nonNeg(u.Thoughts),
					Session:   r.SessionID,
				})
			})
		}
	}
	return out, nil
}

// ----------------------------------------------------------------- opencode

// opencode keeps messages in SQLite (opencode.db, table message, column data
// = JSON) since 1.2, and in storage/message/<session>/*.json before that.
// tokens{input, output, reasoning, cache{read, write}} are disjoint; reasoning
// is billed as output.
type opencode struct{}

func (opencode) Name() string    { return "opencode" }
func (opencode) Display() string { return "opencode" }

func (opencode) root(o Options) string {
	if d := os.Getenv("OPENCODE_DATA_DIR"); d != "" {
		return d
	}
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "opencode")
	}
	return filepath.Join(o.Home, ".local", "share", "opencode")
}

func (c opencode) Paths(o Options) []string {
	r := c.root(o)
	var out []string
	dbs, _ := filepath.Glob(filepath.Join(r, "opencode*.db"))
	out = append(out, dbs...)
	return append(out, existing(filepath.Join(r, "storage", "message"))...)
}

type opencodeMsg struct {
	ID         string  `json:"id"`
	SessionID  string  `json:"sessionID"`
	Role       string  `json:"role"`
	ModelID    string  `json:"modelID"`
	ProviderID string  `json:"providerID"`
	Cost       float64 `json:"cost"`
	Model      *struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
	} `json:"model"`
	Time struct {
		Created int64 `json:"created"`
	} `json:"time"`
	Tokens *struct {
		Input     int64 `json:"input"`
		Output    int64 `json:"output"`
		Reasoning int64 `json:"reasoning"`
		Cache     struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
}

func (c opencode) Collect(o Options) ([]Usage, error) {
	var out []Usage
	seen := map[string]bool{}
	var errs []error
	add := func(m opencodeMsg) {
		if m.Tokens == nil || (m.Role != "" && m.Role != "assistant") {
			return
		}
		if m.ID != "" {
			if seen[m.ID] {
				return
			}
			seen[m.ID] = true
		}
		t := unixMilli(m.Time.Created)
		if !o.in(t) {
			return
		}
		model, prov := m.ModelID, m.ProviderID
		if m.Model != nil && m.Model.ID != "" {
			model, prov = m.Model.ID, m.Model.ProviderID
		}
		if prov == "claude-agent" { // proxied Claude Code: already counted there
			return
		}
		tk := m.Tokens
		out = append(out, Usage{
			Agent: c.Name(), Model: model, Provider: prov, Time: t,
			Input: nonNeg(tk.Input), Output: nonNeg(tk.Output) + nonNeg(tk.Reasoning),
			Reasoning: nonNeg(tk.Reasoning), CacheRead: nonNeg(tk.Cache.Read),
			CacheWrite5m: nonNeg(tk.Cache.Write), LoggedCost: m.Cost, Session: m.SessionID,
		})
	}
	for _, p := range c.Paths(o) {
		if strings.HasSuffix(p, ".db") {
			q := "SELECT data FROM message"
			if !o.Since.IsZero() {
				q += " WHERE time_created >= " + strconv.FormatInt(o.Since.UnixMilli(), 10)
			}
			rows, err := sqliteJSON(p, q)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			for _, r := range rows {
				var s string
				if json.Unmarshal(r["data"], &s) != nil {
					continue
				}
				var m opencodeMsg
				if json.Unmarshal([]byte(s), &m) == nil {
					add(m)
				}
			}
			continue
		}
		for _, f := range walk(p, func(_, base string) bool { return strings.HasSuffix(base, ".json") }) {
			if !o.modifiedSince(f) {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var m opencodeMsg
			if json.Unmarshal(b, &m) == nil {
				add(m)
			}
		}
	}
	if len(out) == 0 && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

// ------------------------------------------------------- Cline / Roo / Kilo

// cline reads VS Code-family extension task logs:
// <editor>/User/globalStorage/<ext>/tasks/<id>/ui_messages.json, where each
// finished request is a say=="api_req_started" entry whose text is JSON
// {tokensIn, tokensOut, cacheWrites, cacheReads, cost}. For Cline tokensIn
// excludes cache; Roo/Kilo switched to including cache in late 2025, which we
// detect per request (tokensIn >= cacheReads+cacheWrites is not enough on its
// own, so Roo/Kilo subtract when the sum fits).
type cline struct {
	name, display, ext, cli string
}

func (c cline) Name() string    { return c.name }
func (c cline) Display() string { return c.display }

func editorRoots(home string) []string {
	var bases []string
	switch runtime.GOOS {
	case "darwin":
		bases = []string{filepath.Join(home, "Library", "Application Support")}
	case "windows":
		bases = []string{os.Getenv("APPDATA")}
	default:
		bases = []string{filepath.Join(home, ".config")}
	}
	var out []string
	for _, b := range bases {
		for _, ed := range []string{"Code", "Code - Insiders", "Cursor", "Windsurf", "VSCodium", "Kiro", "Devin", "Trae"} {
			out = append(out, filepath.Join(b, ed, "User", "globalStorage"))
		}
	}
	out = append(out, filepath.Join(home, ".vscode-server", "data", "User", "globalStorage"))
	return out
}

func (c cline) Paths(o Options) []string {
	var cands []string
	for _, r := range editorRoots(o.Home) {
		cands = append(cands, filepath.Join(r, c.ext, "tasks"))
	}
	if c.cli != "" {
		cands = append(cands, filepath.Join(o.Home, c.cli, "tasks"))
	}
	return existing(cands...)
}

func (c cline) Collect(o Options) ([]Usage, error) {
	var out []Usage
	seen := map[string]bool{}
	for _, root := range c.Paths(o) {
		for _, f := range walk(root, func(_, base string) bool { return base == "ui_messages.json" }) {
			if !o.modifiedSince(f) {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var msgs []struct {
				TS        int64  `json:"ts"`
				Say       string `json:"say"`
				Text      string `json:"text"`
				Partial   bool   `json:"partial"`
				ModelInfo *struct {
					ModelID    string `json:"modelId"`
					ProviderID string `json:"providerId"`
				} `json:"modelInfo"`
			}
			if json.Unmarshal(b, &msgs) != nil {
				continue
			}
			task := filepath.Base(filepath.Dir(f))
			fallbackModel := clineTaskModel(filepath.Join(filepath.Dir(f), "task_metadata.json"))
			for _, m := range msgs {
				if m.Say != "api_req_started" || m.Partial || m.Text == "" {
					continue
				}
				var r struct {
					In, Out, CW, CR int64
					Cost            float64
				}
				var raw struct {
					TokensIn    int64   `json:"tokensIn"`
					TokensOut   int64   `json:"tokensOut"`
					CacheWrites int64   `json:"cacheWrites"`
					CacheReads  int64   `json:"cacheReads"`
					Cost        float64 `json:"cost"`
				}
				if json.Unmarshal([]byte(m.Text), &raw) != nil || raw.TokensIn+raw.TokensOut == 0 {
					continue
				}
				r.In, r.Out, r.CW, r.CR, r.Cost = raw.TokensIn, raw.TokensOut, raw.CacheWrites, raw.CacheReads, raw.Cost
				t := unixMilli(m.TS)
				if !o.in(t) {
					continue
				}
				key := task + "|" + strconv.FormatInt(m.TS, 10)
				if seen[key] {
					continue
				}
				seen[key] = true
				in := r.In
				if c.name != "cline" && in >= r.CR+r.CW && t.After(time.Date(2025, 10, 31, 0, 0, 0, 0, time.UTC)) {
					in -= r.CR + r.CW
				}
				model, prov := fallbackModel, ""
				if m.ModelInfo != nil && m.ModelInfo.ModelID != "" {
					model, prov = m.ModelInfo.ModelID, m.ModelInfo.ProviderID
				}
				if model == "" {
					model = "unknown"
				}
				if prov == "claude-code" { // runs the claude CLI: already in Claude Code's logs
					continue
				}
				out = append(out, Usage{
					Agent: c.name, Model: model, Provider: prov, Time: t,
					Input: nonNeg(in), Output: nonNeg(r.Out), CacheRead: nonNeg(r.CR),
					CacheWrite5m: nonNeg(r.CW), LoggedCost: r.Cost, Session: task,
				})
			}
		}
	}
	return out, nil
}

func clineTaskModel(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var md struct {
		ModelUsage []struct {
			ModelID string `json:"model_id"`
		} `json:"model_usage"`
	}
	if json.Unmarshal(b, &md) != nil || len(md.ModelUsage) == 0 {
		return ""
	}
	return md.ModelUsage[len(md.ModelUsage)-1].ModelID
}

// ---------------------------------------------------------- Grok Build CLI

// grokBuild reads ${GROK_HOME:-~/.grok}/sessions/<cwd>/<id>/updates.jsonl.
// Only turn_completed updates carry usage; inputTokens includes cache reads
// and writes, reasoningTokens is inside outputTokens.
type grokBuild struct{}

func (grokBuild) Name() string    { return "grok-build" }
func (grokBuild) Display() string { return "Grok Build CLI (ex-Cursor)" }

func (grokBuild) Paths(o Options) []string {
	h := os.Getenv("GROK_HOME")
	if h == "" {
		h = filepath.Join(o.Home, ".grok")
	}
	return existing(filepath.Join(h, "sessions"))
}

type grokTok struct {
	Input         int64 `json:"inputTokens"`
	Output        int64 `json:"outputTokens"`
	CachedRead    int64 `json:"cachedReadTokens"`
	CacheCreation int64 `json:"cacheCreationTokens"`
	Reasoning     int64 `json:"reasoningTokens"`
	CostTicks     int64 `json:"costUsdTicks"`
}

func (g grokBuild) Collect(o Options) ([]Usage, error) {
	var out []Usage
	for _, root := range g.Paths(o) {
		for _, f := range walk(root, func(_, base string) bool { return base == "updates.jsonl" }) {
			if !o.modifiedSince(f) {
				continue
			}
			session := filepath.Base(filepath.Dir(f))
			defModel := ""
			if b, err := os.ReadFile(filepath.Join(filepath.Dir(f), "summary.json")); err == nil {
				var s struct {
					Model string `json:"current_model_id"`
				}
				if json.Unmarshal(b, &s) == nil {
					defModel = s.Model
				}
			}
			_ = eachLine(f, func(line []byte) {
				if !bytes.Contains(line, []byte(`"turn_completed"`)) {
					return
				}
				var l struct {
					Timestamp int64 `json:"timestamp"`
					Params    struct {
						Update struct {
							SessionUpdate string `json:"sessionUpdate"`
							Usage         struct {
								grokTok
								ModelUsage map[string]grokTok `json:"modelUsage"`
							} `json:"usage"`
						} `json:"update"`
						Meta struct {
							AgentTS int64 `json:"agentTimestampMs"`
						} `json:"_meta"`
					} `json:"params"`
				}
				if json.Unmarshal(line, &l) != nil || l.Params.Update.SessionUpdate != "turn_completed" {
					return
				}
				t := unixMilli(l.Params.Meta.AgentTS)
				if t.IsZero() && l.Timestamp > 0 {
					t = time.Unix(l.Timestamp, 0)
				}
				if !o.in(t) {
					return
				}
				rows := l.Params.Update.Usage.ModelUsage
				if len(rows) == 0 {
					m := defModel
					if m == "" {
						m = "grok-unknown"
					}
					rows = map[string]grokTok{m: l.Params.Update.Usage.grokTok}
				}
				for model, u := range rows {
					cr, cw := nonNeg(u.CachedRead), nonNeg(u.CacheCreation)
					out = append(out, Usage{
						Agent: g.Name(), Model: strings.TrimSuffix(model, "-build"), Provider: "xai", Time: t,
						Input: nonNeg(u.Input - cr - cw), CacheRead: cr, CacheWrite5m: cw,
						Output: nonNeg(u.Output), Reasoning: nonNeg(u.Reasoning),
						LoggedCost: float64(u.CostTicks) / 1e10, Session: session, Aggregate: true,
					})
				}
			})
		}
	}
	return out, nil
}

// ------------------------------------------------------------ Factory Droid

// factoryDroid reads ~/.factory/sessions/**/<id>.settings.json, which holds
// the session's cumulative tokenUsage. There is no per-request breakdown, so
// a whole session is dated at its providerLockTimestamp (or file mtime).
type factoryDroid struct{}

func (factoryDroid) Name() string    { return "droid" }
func (factoryDroid) Display() string { return "Factory Droid" }

func (factoryDroid) Paths(o Options) []string {
	d := os.Getenv("DROID_SESSIONS_DIR")
	if d == "" {
		d = filepath.Join(o.Home, ".factory", "sessions")
	}
	return existing(d)
}

func (d factoryDroid) Collect(o Options) ([]Usage, error) {
	var out []Usage
	for _, root := range d.Paths(o) {
		for _, f := range walk(root, func(_, base string) bool { return strings.HasSuffix(base, ".settings.json") }) {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var s struct {
				Model    string `json:"model"`
				Provider string `json:"providerLock"`
				LockTS   string `json:"providerLockTimestamp"`
				U        *struct {
					In       int64 `json:"inputTokens"`
					Out      int64 `json:"outputTokens"`
					CW       int64 `json:"cacheCreationTokens"`
					CR       int64 `json:"cacheReadTokens"`
					Thinking int64 `json:"thinkingTokens"`
					Total    int64 `json:"totalTokens"`
				} `json:"tokenUsage"`
			}
			if json.Unmarshal(b, &s) != nil || s.U == nil {
				continue
			}
			t := parseTime(s.LockTS)
			if t.IsZero() {
				if st, err := os.Stat(f); err == nil {
					t = st.ModTime()
				}
			}
			if !o.in(t) {
				continue
			}
			u := s.U
			outTok := u.Out
			if base := u.In + u.Out + u.CW + u.CR; u.Total == 0 || u.Total >= base+u.Thinking {
				outTok += u.Thinking
			}
			model := s.Model
			if model == "" {
				model = "unknown"
			}
			out = append(out, Usage{
				Agent: d.Name(), Model: model, Provider: s.Provider, Time: t,
				Input: nonNeg(u.In), Output: nonNeg(outTok), Reasoning: nonNeg(u.Thinking),
				CacheRead: nonNeg(u.CR), CacheWrite5m: nonNeg(u.CW), Aggregate: true,
				Session: strings.TrimSuffix(filepath.Base(f), ".settings.json"),
			})
		}
	}
	return out, nil
}

// ------------------------------------------------------------------- Goose

// goose reads the sessions table of Goose's sessions.db. Token counts are
// per-session accumulated totals without a cache split.
type goose struct{}

func (goose) Name() string    { return "goose" }
func (goose) Display() string { return "Goose" }

func (goose) Paths(o Options) []string {
	var c []string
	if r := os.Getenv("GOOSE_PATH_ROOT"); r != "" {
		c = append(c, filepath.Join(r, "data", "sessions", "sessions.db"))
	}
	c = append(c,
		filepath.Join(o.Home, ".local", "share", "goose", "sessions", "sessions.db"),
		filepath.Join(o.Home, ".local", "share", "Block", "goose", "sessions", "sessions.db"),
		filepath.Join(o.Home, "Library", "Application Support", "Block", "goose", "sessions", "sessions.db"),
	)
	return existing(c...)
}

func (g goose) Collect(o Options) ([]Usage, error) {
	var out []Usage
	for _, db := range g.Paths(o) {
		rows, err := sqliteJSON(db, `SELECT id, model_config_json, provider_name, created_at,
			COALESCE(accumulated_input_tokens, input_tokens, 0) AS i,
			COALESCE(accumulated_output_tokens, output_tokens, 0) AS o
			FROM sessions WHERE model_config_json IS NOT NULL AND TRIM(model_config_json) != ''`)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			var id, cfg, prov, created string
			var in, outTok int64
			_ = json.Unmarshal(r["id"], &id)
			_ = json.Unmarshal(r["model_config_json"], &cfg)
			_ = json.Unmarshal(r["provider_name"], &prov)
			_ = json.Unmarshal(r["created_at"], &created)
			_ = json.Unmarshal(r["i"], &in)
			_ = json.Unmarshal(r["o"], &outTok)
			var mc struct {
				Model string `json:"model_name"`
			}
			_ = json.Unmarshal([]byte(cfg), &mc)
			t := parseTime(strings.Replace(created, " ", "T", 1) + "Z")
			if t.IsZero() {
				t = parseTime(created)
			}
			if !o.in(t) || in+outTok == 0 {
				continue
			}
			out = append(out, Usage{Agent: g.Name(), Model: mc.Model, Provider: prov, Time: t,
				Input: nonNeg(in), Output: nonNeg(outTok), Session: id, Aggregate: true})
		}
	}
	return out, nil
}

// ------------------------------------------------------------------- Aider

// aider only writes exact token counts to its opt-in analytics log
// (--analytics-log FILE, or AIDER_ANALYTICS_LOG). We read that file;
// .aider.chat.history.md is rounded to "k" and has no per-line time.
type aider struct{}

func (aider) Name() string    { return "aider" }
func (aider) Display() string { return "Aider" }

func (aider) Paths(o Options) []string {
	var c []string
	if p := os.Getenv("AIDER_ANALYTICS_LOG"); p != "" {
		c = append(c, p)
	}
	c = append(c, filepath.Join(o.Home, ".aider", "analytics.jsonl"))
	return existing(c...)
}

func (a aider) Collect(o Options) ([]Usage, error) {
	var out []Usage
	for _, f := range a.Paths(o) {
		_ = eachLine(f, func(line []byte) {
			if !bytes.Contains(line, []byte(`"message_send"`)) {
				return
			}
			var l struct {
				Event string  `json:"event"`
				Time  float64 `json:"time"`
				P     struct {
					Model  string  `json:"main_model"`
					Prompt int64   `json:"prompt_tokens"`
					Compl  int64   `json:"completion_tokens"`
					Cost   float64 `json:"cost"`
				} `json:"properties"`
			}
			if json.Unmarshal(line, &l) != nil || l.Event != "message_send" {
				return
			}
			t := time.Unix(int64(l.Time), 0)
			if !o.in(t) {
				return
			}
			prov, _, _ := strings.Cut(l.P.Model, "/")
			out = append(out, Usage{Agent: a.Name(), Model: l.P.Model, Provider: prov, Time: t,
				Input: nonNeg(l.P.Prompt), Output: nonNeg(l.P.Compl), LoggedCost: l.P.Cost})
		})
	}
	return out, nil
}

// ------------------------------------------------------------------ sqlite

// ErrNoSQLite is returned when a source needs the sqlite3 CLI and it is missing.
var ErrNoSQLite = errors.New("sqlite3 not found in PATH (needed for SQLite-backed agents)")

// sqliteJSON runs a read-only query through the sqlite3 CLI, keeping the
// binary dependency-free. mode=ro reads the WAL so fresh rows are included;
// immutable=1 is the fallback when the DB directory is not writable.
func sqliteJSON(db, query string) ([]map[string]json.RawMessage, error) {
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		return nil, ErrNoSQLite
	}
	var lastErr error
	// SQLite URI paths need ? and # escaped (seen in "App Support#1" style dirs).
	path := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(filepath.ToSlash(db))
	for _, uri := range []string{"file:" + path + "?mode=ro", "file:" + path + "?immutable=1"} {
		cmd := exec.Command(bin, "-readonly", "-json", uri, query)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		b, err := cmd.Output()
		if err != nil {
			lastErr = errors.New(db + ": " + strings.TrimSpace(stderr.String()))
			continue
		}
		var rows []map[string]json.RawMessage
		if len(bytes.TrimSpace(b)) == 0 {
			return nil, nil
		}
		if err := json.Unmarshal(b, &rows); err != nil {
			return nil, err
		}
		return rows, nil
	}
	return nil, lastErr
}
