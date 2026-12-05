// Package collect reads the local session logs that coding agents leave on
// disk and turns them into normalized per-request token usage.
package collect

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"
)

// Usage is one billed model call (or the closest unit an agent records).
//
// Token fields are disjoint: Input never includes cached tokens, and Output
// already includes reasoning/thinking tokens (they are billed as output by
// every provider we price). Reasoning is informational only.
type Usage struct {
	Agent        string
	Model        string
	Provider     string // optional hint from the log ("anthropic", "openai", "ollama", ...)
	Time         time.Time
	Input        int64
	Output       int64
	CacheRead    int64
	CacheWrite5m int64
	CacheWrite1h int64
	Reasoning    int64
	Fast         bool    // Claude fast mode (premium-priced)
	GeoUS        bool    // Claude inference_geo "us" (1.1x on 4.6+)
	Requests     int64   // API calls this record stands for (0 = 1)
	Aggregate    bool    // totals over several calls (session/turn): no long-context tier
	Premium      float64 // vendor billing units the agent logged (Copilot premium requests)
	LoggedCost   float64 // cost the agent itself wrote, if any (USD)
	Session      string
}

// Total returns all tokens processed by the call.
func (u Usage) Total() int64 {
	return u.Input + u.Output + u.CacheRead + u.CacheWrite5m + u.CacheWrite1h
}

// Options narrows what a collector reads.
type Options struct {
	Since time.Time
	Until time.Time
	Home  string
	// QuotaLog is the Claude Code rate-limit log `agentroi statusline`
	// writes (QuotaLogPath); empty skips it.
	QuotaLog string
}

// Collector finds and parses one agent's local data.
type Collector interface {
	Name() string    // stable id, e.g. "claude-code"
	Display() string // human name, e.g. "Claude Code"
	// Paths returns the roots that exist on this machine (empty = not installed / no data).
	Paths(o Options) []string
	Collect(o Options) ([]Usage, error)
}

// All returns every known collector, in display order.
func All() []Collector {
	return []Collector{
		claudeCode{},
		codex{},
		geminiCLI{name: "gemini-cli", display: "Gemini CLI", dir: ".gemini"},
		antigravity{},
		qwenCode{},
		kimi{},
		zcode{},
		copilotCLI{},
		opencode{},
		cline{name: "cline", display: "Cline", ext: "saoudrizwan.claude-dev", cli: ".cline/data"},
		cline{name: "roo-code", display: "Roo Code", ext: "rooveterinaryinc.roo-cline"},
		cline{name: "kilo-code", display: "Kilo Code", ext: "kilocode.kilo-code"},
		grokBuild{},
		factoryDroid{},
		goose{},
		aider{},
	}
}

func (o Options) in(t time.Time) bool {
	if t.IsZero() {
		return false
	}
	if !o.Since.IsZero() && t.Before(o.Since) {
		return false
	}
	if !o.Until.IsZero() && !t.Before(o.Until) {
		return false
	}
	return true
}

// modifiedSince is a cheap file-level prefilter: a log file whose mtime is
// before Since cannot contain entries inside the window.
func (o Options) modifiedSince(path string) bool {
	if o.Since.IsZero() {
		return true
	}
	st, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !st.ModTime().Before(o.Since)
}

// parallel runs fn(0..n-1) on GOMAXPROCS workers.
func parallel(n int, fn func(i int)) {
	workers := runtime.GOMAXPROCS(0)
	if workers > n {
		workers = n
	}
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				fn(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		next <- i
	}
	close(next)
	wg.Wait()
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// existing keeps the paths that exist, once each (symlinks resolved), so the
// same directory reached twice (e.g. CLAUDE_CONFIG_DIR=~/.claude) is read once.
func existing(paths ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range paths {
		if !exists(p) {
			continue
		}
		key := filepath.Clean(p)
		if r, err := filepath.EvalSymlinks(key); err == nil {
			key = r
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	return out
}

// walk returns files under root whose base name matches pred, sorted.
func walk(root string, pred func(path, base string) bool) []string {
	var out []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if pred(p, d.Name()) {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// eachLine streams a file line by line; lines can be several MB (tool output).
func eachLine(path string, fn func(line []byte)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			// Line longer than the buffer: assemble it.
			buf := append([]byte(nil), line...)
			for err == bufio.ErrBufferFull {
				line, err = r.ReadSlice('\n')
				buf = append(buf, line...)
			}
			fn(buf)
		} else if len(line) > 0 {
			fn(line)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil && err != bufio.ErrBufferFull {
			return err
		}
	}
}

func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.000Z07:00", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func unixMilli(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	if ms < 1e11 { // seconds
		return time.Unix(ms, 0)
	}
	return time.UnixMilli(ms)
}

func nonNeg(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}
