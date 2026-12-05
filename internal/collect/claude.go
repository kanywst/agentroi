package collect

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// claudeCode reads ~/.claude/projects/**/*.jsonl (and ~/.config/claude,
// $CLAUDE_CONFIG_DIR). Every assistant line carries message.usage; one API
// response is often split across several lines that repeat the same usage,
// and resumed/forked sessions copy old lines into new files, so we dedup by
// message.id + requestId and keep the largest output count seen.
type claudeCode struct{}

func (claudeCode) Name() string    { return "claude-code" }
func (claudeCode) Display() string { return "Claude Code" }

func (claudeCode) Paths(o Options) []string {
	var roots []string
	if env := os.Getenv("CLAUDE_CONFIG_DIR"); env != "" {
		for _, d := range strings.Split(env, ",") {
			roots = append(roots, filepath.Join(strings.TrimSpace(d), "projects"))
		}
	}
	roots = append(roots,
		filepath.Join(o.Home, ".claude", "projects"),
		filepath.Join(o.Home, ".config", "claude", "projects"),
	)
	return existing(roots...)
}

type claudeLine struct {
	Type      string   `json:"type"`
	Timestamp string   `json:"timestamp"`
	RequestID string   `json:"requestId"`
	SessionID string   `json:"sessionId"`
	CostUSD   *float64 `json:"costUSD"`
	IsAPIErr  bool     `json:"isApiErrorMessage"`
	Message   struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			Input         int64 `json:"input_tokens"`
			CacheCreate   int64 `json:"cache_creation_input_tokens"`
			CacheRead     int64 `json:"cache_read_input_tokens"`
			Output        int64 `json:"output_tokens"`
			CacheCreation *struct {
				E5m int64 `json:"ephemeral_5m_input_tokens"`
				E1h int64 `json:"ephemeral_1h_input_tokens"`
			} `json:"cache_creation"`
			OutputDetails *struct {
				Thinking int64 `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
			Speed string `json:"speed"`
			Geo   string `json:"inference_geo"`
		} `json:"usage"`
	} `json:"message"`
}

var (
	bUsage     = []byte(`"usage"`)
	bAssistant = []byte(`"assistant"`)
)

func (c claudeCode) Collect(o Options) ([]Usage, error) {
	readQuotaLog(o.QuotaLog, o)
	var files []string
	for _, root := range c.Paths(o) {
		for _, f := range walk(root, func(_, base string) bool { return strings.HasSuffix(base, ".jsonl") }) {
			if o.modifiedSince(f) {
				files = append(files, f)
			}
		}
	}
	// Parse files in parallel (the transcripts can be GBs), then dedup in
	// file order so the result does not depend on scheduling.
	perFile := make([][]keyed, len(files))
	parallel(len(files), func(i int) { perFile[i] = c.parseFile(files[i], o) })

	byKey := map[string]int{}
	var out []Usage
	for _, recs := range perFile {
		for _, r := range recs {
			if r.key == "" {
				out = append(out, r.u)
				continue
			}
			if i, ok := byKey[r.key]; ok {
				if r.u.Output > out[i].Output {
					out[i] = r.u
				}
				continue
			}
			byKey[r.key] = len(out)
			out = append(out, r.u)
		}
	}
	return out, nil
}

type keyed struct {
	key string
	u   Usage
}

func (c claudeCode) parseFile(f string, o Options) []keyed {
	var recs []keyed
	_ = eachLine(f, func(line []byte) {
		if !bytes.Contains(line, bUsage) || !bytes.Contains(line, bAssistant) {
			return
		}
		var l claudeLine
		if json.Unmarshal(line, &l) != nil || l.Type != "assistant" || l.Message.Usage == nil || l.IsAPIErr {
			return
		}
		m := l.Message.Model
		if m == "" || m == "<synthetic>" {
			return
		}
		t := parseTime(l.Timestamp)
		if !o.in(t) {
			return
		}
		u := l.Message.Usage
		rec := Usage{
			Agent:     c.Name(),
			Model:     m,
			Provider:  "anthropic",
			Time:      t,
			Input:     u.Input,
			Output:    u.Output,
			CacheRead: u.CacheRead,
			Fast:      u.Speed == "fast",
			GeoUS:     u.Geo == "us",
			Session:   l.SessionID,
		}
		if u.CacheCreation != nil && u.CacheCreation.E5m+u.CacheCreation.E1h > 0 {
			rec.CacheWrite5m = u.CacheCreation.E5m
			rec.CacheWrite1h = u.CacheCreation.E1h
		} else {
			rec.CacheWrite5m = u.CacheCreate
		}
		if u.OutputDetails != nil {
			rec.Reasoning = u.OutputDetails.Thinking
		}
		if l.CostUSD != nil {
			rec.LoggedCost = *l.CostUSD
		}
		key := ""
		switch {
		case l.Message.ID != "" && l.RequestID != "":
			key = l.Message.ID + ":" + l.RequestID
		case l.Message.ID != "":
			key = l.Message.ID + ":" + l.SessionID + ":" + l.Timestamp
		}
		recs = append(recs, keyed{key, rec})
	})
	return recs
}
