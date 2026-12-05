package collect

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Claude Code does not write its rate limits to the transcripts. It hands
// them to the status line command on stdin instead, so `agentroi statusline`
// appends each change to a small log that the report reads back.

// QuotaLogPath is the log of Claude Code rate-limit readings.
func QuotaLogPath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "agentroi", "claude-quota.jsonl")
}

type statusWindow struct {
	UsedPct  *float64        `json:"used_percentage"`
	ResetsAt json.RawMessage `json:"resets_at"` // unix seconds; anything else is ignored
}

func (w statusWindow) resets() time.Time {
	var f float64
	if json.Unmarshal(w.ResetsAt, &f) != nil || f <= 0 {
		return time.Time{}
	}
	return time.Unix(int64(f), 0)
}

// statusInput is the part of Claude Code's status line JSON that matters here.
type statusInput struct {
	RateLimits struct {
		FiveHour *statusWindow `json:"five_hour"`
		SevenDay *statusWindow `json:"seven_day"`
	} `json:"rate_limits"`
}

// ParseStatus reads Claude Code's status line JSON. Windows that are absent
// (API-key users, or before the session's first response) are left out.
func ParseStatus(b []byte, now time.Time) ([]Quota, error) {
	var in statusInput
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, err
	}
	var out []Quota
	for _, w := range []struct {
		d time.Duration
		s *statusWindow
	}{{5 * time.Hour, in.RateLimits.FiveHour}, {7 * 24 * time.Hour, in.RateLimits.SevenDay}} {
		if w.s == nil || w.s.UsedPct == nil {
			continue
		}
		out = append(out, Quota{Agent: "claude-code", Window: w.d, UsedPct: *w.s.UsedPct, ResetsAt: w.s.resets(), At: now})
	}
	return out, nil
}

// AppendQuotaLog appends the readings that differ from the last ones logged
// for the same window. The status line runs after every message, so most
// calls write nothing.
func AppendQuotaLog(path string, qs []Quota) error {
	if path == "" || len(qs) == 0 {
		return nil
	}
	last := map[time.Duration]Quota{}
	if f, err := os.Open(path); err == nil {
		// Only the tail matters; the newest reading of each window is near the end.
		if st, err := f.Stat(); err == nil && st.Size() > 64<<10 {
			_, _ = f.Seek(-64<<10, io.SeekEnd)
		}
		b, _ := io.ReadAll(f)
		f.Close()
		for _, line := range bytes.Split(b, []byte{'\n'}) {
			var q Quota
			if json.Unmarshal(line, &q) == nil && q.Window > 0 {
				last[q.Window] = q
			}
		}
	}
	var buf bytes.Buffer
	for _, q := range qs {
		if l, ok := last[q.Window]; ok && l.UsedPct == q.UsedPct && l.ResetsAt.Equal(q.ResetsAt) {
			continue
		}
		b, _ := json.Marshal(q)
		buf.Write(append(b, '\n'))
	}
	if buf.Len() == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	trimQuotaLog(path)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(buf.Bytes())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// readQuotaLog adds the logged Claude Code readings inside the window.
func readQuotaLog(path string, o Options) {
	if path == "" {
		return
	}
	_ = eachLine(path, func(line []byte) {
		var q Quota
		if json.Unmarshal(line, &q) == nil && q.Window > 0 && o.in(q.At) {
			addQuota(q)
		}
	})
}

// quotaLogMax bounds the log; past it, readings older than quotaLogKeep go.
const (
	quotaLogMax  = 2 << 20
	quotaLogKeep = 90 * 24 * time.Hour
)

func trimQuotaLog(path string) {
	st, err := os.Stat(path)
	if err != nil || st.Size() < quotaLogMax {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-quotaLogKeep)
	var keep bytes.Buffer
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		var q Quota
		if json.Unmarshal(line, &q) == nil && q.At.After(cutoff) {
			keep.Write(append(line, '\n'))
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "claude-quota-*.tmp")
	if err != nil {
		return
	}
	_, werr := tmp.Write(keep.Bytes())
	if cerr := tmp.Close(); werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return
	}
	_ = os.Rename(tmp.Name(), path)
}
