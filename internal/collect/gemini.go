package collect

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// geminiCLI reads Gemini CLI chat recordings:
// ~/.gemini/tmp/<project-hash>/chats/session-*.json. Each "gemini" message has
// tokens{input, output, cached, thoughts, tool, total}; input includes cached
// (Gemini's promptTokenCount semantics), thoughts are billed as output.
// Newer builds write JSONL with one message object per line; both are read.
type geminiCLI struct {
	name, display, dir string
}

func (g geminiCLI) Name() string    { return g.name }
func (g geminiCLI) Display() string { return g.display }

func (g geminiCLI) Paths(o Options) []string {
	return existing(filepath.Join(o.Home, g.dir, "tmp"))
}

type geminiMsg struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Model     string `json:"model"`
	Tokens    *struct {
		Input    int64 `json:"input"`
		Output   int64 `json:"output"`
		Cached   int64 `json:"cached"`
		Thoughts int64 `json:"thoughts"`
		Tool     int64 `json:"tool"`
		Total    int64 `json:"total"`
	} `json:"tokens"`
}

func (g geminiCLI) Collect(o Options) ([]Usage, error) {
	var out []Usage
	seen := map[string]bool{}
	provider := "google"
	add := func(session string, m geminiMsg) {
		if m.Tokens == nil || m.Type == "user" {
			return
		}
		t := parseTime(m.Timestamp)
		if !o.in(t) {
			return
		}
		if m.ID != "" {
			if seen[m.ID] {
				return
			}
			seen[m.ID] = true
		}
		tk := m.Tokens
		cached := nonNeg(tk.Cached)
		// Gemini's promptTokenCount includes cached tokens, and the CLI's
		// input mirrors it when total == input+output+thoughts+tool. Some
		// builds record input already net of cache; only subtract when the
		// total says cached is inside input.
		input := nonNeg(tk.Input)
		if tk.Total == 0 || tk.Total == tk.Input+tk.Output+tk.Thoughts+tk.Tool {
			input = nonNeg(tk.Input - cached)
		}
		model := m.Model
		if model == "" {
			model = "gemini-2.5-pro"
		}
		out = append(out, Usage{
			Agent:     g.name,
			Model:     model,
			Provider:  provider,
			Time:      t,
			Input:     input + nonNeg(tk.Tool),
			CacheRead: cached,
			Output:    nonNeg(tk.Output) + nonNeg(tk.Thoughts),
			Reasoning: nonNeg(tk.Thoughts),
			Session:   session,
		})
	}
	for _, root := range g.Paths(o) {
		files := walk(root, func(p, base string) bool {
			return strings.Contains(p, string(filepath.Separator)+"chats"+string(filepath.Separator)) &&
				(strings.HasSuffix(base, ".json") || strings.HasSuffix(base, ".jsonl"))
		})
		for _, f := range files {
			if !o.modifiedSince(f) {
				continue
			}
			session := strings.TrimSuffix(filepath.Base(f), filepath.Ext(f))
			if strings.HasSuffix(f, ".jsonl") {
				_ = eachLine(f, func(line []byte) {
					if !bytes.Contains(line, []byte(`"tokens"`)) {
						return
					}
					var m geminiMsg
					if json.Unmarshal(line, &m) == nil {
						add(session, m)
					}
				})
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var doc struct {
				SessionID string      `json:"sessionId"`
				Messages  []geminiMsg `json:"messages"`
			}
			if json.Unmarshal(b, &doc) != nil {
				continue
			}
			if doc.SessionID != "" {
				session = doc.SessionID
			}
			for _, m := range doc.Messages {
				add(session, m)
			}
		}
	}
	return out, nil
}
