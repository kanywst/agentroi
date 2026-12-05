// Package plans holds the subscription catalog (which plan costs what, and
// which agents it covers) and resolves the user's own plans.
package plans

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed plans.json
var catalogJSON []byte

type Plan struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	USD     float64  `json:"usd"`
	Aliases []string `json:"aliases"`
	Billing string   `json:"billing"` // overrides the subscription's billing when set
	// WeeklyCapacity is the weekly usage limit relative to the
	// subscription's smallest paid plan (0 = not published).
	WeeklyCapacity float64 `json:"weekly_capacity"`
}

type Subscription struct {
	ID      string   `json:"id"`
	Vendor  string   `json:"vendor"`
	Name    string   `json:"name"`
	Billing string   `json:"billing"` // quota | credits | byok
	Agents  []string `json:"agents"`
	Source  string   `json:"source"`
	Note    string   `json:"note"`
	Plans   []Plan   `json:"plans"`
}

type NoData struct {
	Name string `json:"name"`
	Note string `json:"note"`
}

type Catalog struct {
	AsOf          string         `json:"as_of"`
	Subscriptions []Subscription `json:"subscriptions"`
	NoLocalData   []NoData       `json:"no_local_data"`
}

func Load() (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(catalogJSON, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// ForAgent returns the subscription that covers an agent.
func (c *Catalog) ForAgent(agent string) *Subscription {
	for i := range c.Subscriptions {
		for _, a := range c.Subscriptions[i].Agents {
			if a == agent {
				return &c.Subscriptions[i]
			}
		}
	}
	return nil
}

// Sub finds a subscription by id, or by an agent it covers.
func (c *Catalog) Sub(id string) *Subscription {
	id = strings.ToLower(id)
	for i := range c.Subscriptions {
		if c.Subscriptions[i].ID == id {
			return &c.Subscriptions[i]
		}
	}
	return c.ForAgent(id)
}

// Find looks a plan up by id, name or alias.
func (s *Subscription) Find(q string) *Plan {
	q = strings.ToLower(strings.TrimSpace(q))
	for i := range s.Plans {
		p := &s.Plans[i]
		if p.ID == q || strings.ToLower(p.Name) == q {
			return p
		}
		for _, a := range p.Aliases {
			if a == q {
				return p
			}
		}
	}
	return nil
}

// Choice is the plan the user is on for one subscription.
type Choice struct {
	Sub    *Subscription
	Plan   Plan
	Source string // "flag", "config", "auto", "auto?" (guessed)
}

// Billing returns how the chosen plan bills.
func (ch Choice) Billing() string {
	if ch.Plan.Billing != "" {
		return ch.Plan.Billing
	}
	return ch.Sub.Billing
}

// Parse reads "sub=plan" or "sub=<usd>" (agent ids work as the key too).
func (c *Catalog) Parse(spec string) (Choice, error) {
	k, v, ok := strings.Cut(spec, "=")
	if !ok {
		return Choice{}, fmt.Errorf("plan %q: want SUBSCRIPTION=PLAN or SUBSCRIPTION=USD (e.g. claude=max-5x, chatgpt=20)", spec)
	}
	s := c.Sub(strings.TrimSpace(k))
	if s == nil {
		return Choice{}, fmt.Errorf("plan %q: unknown subscription %q (see `agentroi plans`)", spec, k)
	}
	v = strings.TrimSpace(v)
	if usd, err := strconv.ParseFloat(strings.TrimPrefix(v, "$"), 64); err == nil {
		return Choice{Sub: s, Plan: Plan{ID: "custom", Name: fmt.Sprintf("custom $%g", usd), USD: usd}}, nil
	}
	if v == "none" || v == "api" {
		return Choice{Sub: s, Plan: Plan{ID: "none", Name: "no subscription (API)", Billing: "api"}}, nil
	}
	p := s.Find(v)
	if p == nil {
		var ids []string
		for _, p := range s.Plans {
			ids = append(ids, p.ID)
		}
		return Choice{}, fmt.Errorf("plan %q: %s has no plan %q (have: %s, or a USD amount)", spec, s.ID, v, strings.Join(ids, ", "))
	}
	return Choice{Sub: s, Plan: *p}, nil
}

// ConfigPath is ~/.config/agentroi/config.json (or $XDG_CONFIG_HOME).
func ConfigPath() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "agentroi", "config.json")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config", "agentroi", "config.json")
}

type Config struct {
	Plans map[string]string `json:"plans"` // subscription -> plan id or USD
}

func ReadConfig(path string) (Config, error) {
	var cfg Config
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func WriteConfig(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// FromCodex maps Codex's logged rate_limits.plan_type to a ChatGPT plan.
// "pro" is ambiguous across the $100/$200/$500 tiers, so it is a guess.
func (c *Catalog) FromCodex(planType string) (Choice, bool) {
	s := c.Sub("chatgpt")
	if s == nil || planType == "" {
		return Choice{}, false
	}
	pt := strings.ToLower(planType)
	id, src := pt, "auto"
	switch pt {
	case "pro":
		id, src = "pro-100", "auto?"
	case "team", "business", "enterprise", "edu":
		id = "business"
	}
	p := s.Find(id)
	if p == nil {
		return Choice{}, false
	}
	return Choice{Sub: s, Plan: *p, Source: src}, true
}
