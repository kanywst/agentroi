package history

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMergeKeepsWhatLogsLost(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.Local)
	s := Load("")
	s.Merge(map[string]map[string]float64{
		"2026-10-01": {"claude": 48, "chatgpt": 2},
		"2026-12-01": {"claude": 10},
	}, now)
	// Claude's October transcripts are partly gone and Codex's are still there;
	// December was repriced lower.
	s.Merge(map[string]map[string]float64{
		"2026-10-01": {"claude": 24, "chatgpt": 3},
		"2026-12-01": {"claude": 8},
	}, now)
	if got := s.Days["2026-10-01"]; got["claude"] != 48 || got["chatgpt"] != 3 {
		t.Fatalf("october %v", got)
	}
	if got := s.Days["2026-12-01"]["claude"]; got != 8 {
		t.Fatalf("december %v", got)
	}
}

func TestBrokenFileIsNotOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	if err := os.WriteFile(path, []byte(`{"days":{"2026-10-01":`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Load(path)
	s.Merge(map[string]map[string]float64{"2026-12-01": {"claude": 1}}, time.Now())
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != `{"days":{"2026-10-01":` {
		t.Fatalf("broken file was overwritten: %s", b)
	}
	// a good file round-trips
	good := filepath.Join(t.TempDir(), "h.json")
	s = Load(good)
	s.Merge(map[string]map[string]float64{"2026-12-01": {"claude": 1}}, time.Now())
	if err := s.Save(good); err != nil {
		t.Fatal(err)
	}
	if Load(good).Days["2026-12-01"]["claude"] != 1 {
		t.Fatal("round trip")
	}
}
