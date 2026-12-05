package collect

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestCodexRateLimits(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", "")
	TakeQuotas()
	rl := func(ts string, pct float64) string {
		return `{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"token_count","info":null,"rate_limits":{"primary":{"used_percent":` +
			ftoa(pct) + `,"window_minutes":300,"resets_at":1796000000},"secondary":{"used_percent":12.5,"window_minutes":10080,"resets_at":1796500000},"plan_type":"plus"}}}` + "\n"
	}
	body := rl("2026-11-02T10:00:00Z", 40) + rl("2026-11-02T10:00:05Z", 40) + rl("2026-11-02T11:00:00Z", 75) + rl("2026-10-01T11:00:00Z", 99)
	write(t, filepath.Join(home, ".codex/sessions/2026/11/02/rollout-q.jsonl"), body)
	if _, err := (codex{}).Collect(opts(home)); err != nil {
		t.Fatal(err)
	}
	var five, week []Quota
	for _, q := range TakeQuotas() {
		switch q.Window {
		case 5 * time.Hour:
			five = append(five, q)
		case 7 * 24 * time.Hour:
			week = append(week, q)
		}
	}
	// the repeated 40% reading is kept once; the October one is outside the window
	if len(five) != 2 || five[1].UsedPct != 75 || len(week) != 1 || week[0].UsedPct != 12.5 {
		t.Fatalf("five=%+v week=%+v", five, week)
	}
	if !five[0].ResetsAt.Equal(time.Unix(1796000000, 0)) {
		t.Fatalf("resets_at %v", five[0].ResetsAt)
	}
}

func TestStatusQuotaLog(t *testing.T) {
	TakeQuotas()
	log := filepath.Join(t.TempDir(), "claude-quota.jsonl")
	at := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	in := []byte(`{"model":{"display_name":"Opus"},"rate_limits":{"five_hour":{"used_percentage":23.5,"resets_at":1796000000},"seven_day":{"used_percentage":41.2,"resets_at":1796500000}}}`)
	qs, err := ParseStatus(in, at)
	if err != nil || len(qs) != 2 || qs[1].Window != 7*24*time.Hour || qs[1].UsedPct != 41.2 {
		t.Fatalf("qs=%+v err=%v", qs, err)
	}
	// the same reading twice writes one line per window
	for range 2 {
		if err := AppendQuotaLog(log, qs); err != nil {
			t.Fatal(err)
		}
	}
	qs2, _ := ParseStatus([]byte(`{"rate_limits":{"seven_day":{"used_percentage":55,"resets_at":1796500000}}}`), at.Add(time.Hour))
	if err := AppendQuotaLog(log, qs2); err != nil {
		t.Fatal(err)
	}
	readQuotaLog(log, opts(""))
	got := TakeQuotas()
	if len(got) != 3 || got[2].UsedPct != 55 {
		t.Fatalf("got %+v", got)
	}
	// API-key sessions have no rate_limits
	if qs, err := ParseStatus([]byte(`{"model":{}}`), at); err != nil || len(qs) != 0 {
		t.Fatalf("no limits: %+v %v", qs, err)
	}
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
