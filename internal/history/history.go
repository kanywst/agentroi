// Package history keeps the API value of each past day, per subscription, so
// months stay comparable after the agents delete their logs (Claude Code
// removes transcripts after 30 days by default).
package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Store is the on-disk cache.
type Store struct {
	Version int                           `json:"version"`
	Days    map[string]map[string]float64 `json:"days"` // YYYY-MM-DD -> subscription id -> USD
	Last    *Last                         `json:"last,omitempty"`

	broken bool // the file exists but did not parse: never overwrite it
}

// Retention is how far back the agents' logs are taken to be complete.
// Claude Code deletes transcripts older than 30 days by default, by file,
// so an older day may have lost some of its sessions.
const Retention = 28 * 24 * time.Hour

// Last is the headline of the most recent default report, for the status line.
type Last struct {
	At       time.Time `json:"at"`
	Return   float64   `json:"return"`
	ValueUSD float64   `json:"value_usd_per_month"`
	FeeUSD   float64   `json:"fee_usd_per_month"`
}

// Path is the cache file.
func Path() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "agentroi", "history.json")
}

// Load reads the store; a missing or unreadable file is an empty store.
func Load(path string) *Store {
	s := &Store{Version: 1, Days: map[string]map[string]float64{}}
	if path == "" {
		return s
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	var in Store
	if json.Unmarshal(b, &in) != nil || in.Days == nil {
		s.broken = true
		return s
	}
	in.Version = 1
	return &in
}

// Merge folds a fresh scan in, per day and subscription. Inside Retention
// the fresh value replaces the cached one (prices or deduplication may have
// changed it). Older days keep the larger of the two: their logs may be
// partly or wholly gone. Days and subscriptions missing from fresh are kept.
func (s *Store) Merge(fresh map[string]map[string]float64, now time.Time) {
	cutoff := now.Add(-Retention).Format("2006-01-02")
	for d, subs := range fresh {
		cur := s.Days[d]
		if cur == nil {
			cur = map[string]float64{}
			s.Days[d] = cur
		}
		for sub, v := range subs {
			if d >= cutoff || v > cur[sub] {
				cur[sub] = v
			}
		}
	}
}

// Save writes the store atomically. A store loaded from a file that did not
// parse is not saved, so one bad write cannot erase the history.
func (s *Store) Save(path string) error {
	if path == "" || s.broken {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "history-*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	return os.Rename(f.Name(), path)
}

// Month is one calendar month's value per subscription.
type Month struct {
	Month  string             `json:"month"` // YYYY-MM
	Days   int                `json:"days_with_usage"`
	Value  map[string]float64 `json:"value_usd"` // subscription id -> USD
	Total  float64            `json:"total_usd"`
	First  string             `json:"first_day"`
	Last   string             `json:"last_day"`
	Partly bool               `json:"in_progress,omitempty"`
}

// Months groups the days by calendar month, oldest first.
func (s *Store) Months(now time.Time) []Month {
	by := map[string]*Month{}
	for d, subs := range s.Days {
		if len(d) < 7 {
			continue
		}
		key := d[:7]
		m := by[key]
		if m == nil {
			m = &Month{Month: key, Value: map[string]float64{}}
			by[key] = m
		}
		used := false
		for sub, v := range subs {
			m.Value[sub] += v
			m.Total += v
			used = used || v > 0
		}
		if used {
			m.Days++
		}
		if m.First == "" || d < m.First {
			m.First = d
		}
		if d > m.Last {
			m.Last = d
		}
	}
	var out []Month
	for _, m := range by {
		m.Partly = m.Month == now.Format("2006-01")
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Month < out[j].Month })
	return out
}
