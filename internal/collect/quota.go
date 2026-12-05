package collect

import (
	"sync"
	"time"
)

// Quota is one reading of a usage limit that an agent wrote down: how much of
// a rolling window (five hours, a week) had been used at that moment.
type Quota struct {
	Agent    string        `json:"agent"`
	Window   time.Duration `json:"window"`
	UsedPct  float64       `json:"used_pct"`
	ResetsAt time.Time     `json:"resets_at"`
	At       time.Time     `json:"at"`
}

var (
	quotaMu sync.Mutex
	quotas  []Quota
)

func addQuota(q Quota) {
	quotaMu.Lock()
	quotas = append(quotas, q)
	quotaMu.Unlock()
}

// TakeQuotas returns the readings gathered by Collect calls since the last
// TakeQuotas, and forgets them.
func TakeQuotas() []Quota {
	quotaMu.Lock()
	defer quotaMu.Unlock()
	q := quotas
	quotas = nil
	return q
}
