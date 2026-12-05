// Package report aggregates priced usage into per-agent and per-subscription
// value and renders it.
package report

import (
	"sort"
	"strings"
	"time"

	"github.com/kanywst/agentroi/internal/collect"
	"github.com/kanywst/agentroi/internal/plans"
	"github.com/kanywst/agentroi/internal/pricing"
)

// DaysPerMonth converts a window's value to a monthly pace.
const DaysPerMonth = 30.44

type Tokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Reasoning  int64 `json:"reasoning"`
}

func (t *Tokens) add(u collect.Usage) {
	t.Input += u.Input
	t.Output += u.Output
	t.CacheRead += u.CacheRead
	t.CacheWrite += u.CacheWrite5m + u.CacheWrite1h
	t.Reasoning += u.Reasoning
}

func (t Tokens) Total() int64 { return t.Input + t.Output + t.CacheRead + t.CacheWrite }

type ModelRow struct {
	Model    string  `json:"model"`
	PriceKey string  `json:"price_key,omitempty"`
	Requests int64   `json:"requests"`
	Tokens   Tokens  `json:"tokens"`
	USD      float64 `json:"usd"`
	Priced   bool    `json:"priced"`
	Logged   bool    `json:"from_logged_cost,omitempty"`
}

type AgentRow struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Requests     int64       `json:"requests"`
	Sessions     int         `json:"sessions"`
	ActiveDays   int         `json:"active_days"`
	Tokens       Tokens      `json:"tokens"`
	USD          float64     `json:"usd"`
	UnpricedToks int64       `json:"unpriced_tokens"`
	FastNoPrice  int64       `json:"fast_mode_requests_at_standard_price,omitempty"`
	Models       []*ModelRow `json:"models"`
	First        time.Time   `json:"first"`
	Last         time.Time   `json:"last"`
	Err          string      `json:"error,omitempty"`
}

type Alt struct {
	Plan   string  `json:"plan"`
	USD    float64 `json:"usd"`
	Return float64 `json:"return"`
}

type SubRow struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Billing    string   `json:"billing"`
	Agents     []string `json:"agents"`
	Plan       string   `json:"plan,omitempty"`
	PlanSource string   `json:"plan_source,omitempty"`
	FeeUSD     float64  `json:"fee_usd_per_month"`
	HasPlan    bool     `json:"has_plan"`
	ValueUSD   float64  `json:"value_usd"`           // in the window
	MonthlyUSD float64  `json:"value_usd_per_month"` // window pace scaled to a month
	Return     float64  `json:"return"`              // MonthlyUSD / FeeUSD (0 when no fee)
	Alts       []Alt    `json:"if_on_plan,omitempty"`
	Note       string   `json:"note,omitempty"`
}

type Report struct {
	Since       time.Time      `json:"since"`
	Until       time.Time      `json:"until"`
	Days        float64        `json:"days"`
	Agents      []*AgentRow    `json:"agents"`
	Subs        []*SubRow      `json:"subscriptions"`
	TotalFee    float64        `json:"total_fee_usd_per_month"`
	TotalValue  float64        `json:"total_value_usd_per_month"` // subscriptions with a fee only
	Return      float64        `json:"return"`
	AllValue    float64        `json:"all_value_usd_per_month"` // every agent, incl. BYOK
	PricesAsOf  string         `json:"prices_as_of"`
	PlansAsOf   string         `json:"plans_as_of"`
	NoLocalData []plans.NoData `json:"no_local_data"`
}

// AgentData is one collector's output.
type AgentData struct {
	C     collect.Collector
	Usage []collect.Usage
	Err   error
}

// Build prices usage and joins it with the chosen plans.
func Build(data []AgentData, tbl *pricing.Table, cat *plans.Catalog, chosen map[string]plans.Choice, since, until time.Time) *Report {
	r := &Report{Since: since, Until: until, PricesAsOf: tbl.Generated, PlansAsOf: cat.AsOf, NoLocalData: cat.NoLocalData}
	r.Days = until.Sub(since).Hours() / 24
	if r.Days <= 0 {
		r.Days = 1
	}
	scale := DaysPerMonth / r.Days

	byAgent := map[string]*AgentRow{}
	subValue := map[string]float64{}
	subAgents := map[string][]string{}
	for _, d := range data {
		a := &AgentRow{ID: d.C.Name(), Name: d.C.Display()}
		if d.Err != nil {
			a.Err = d.Err.Error()
		}
		models := map[string]*ModelRow{}
		sessions := map[string]bool{}
		days := map[string]bool{}
		for _, u := range d.Usage {
			if u.Total() == 0 && u.LoggedCost == 0 {
				continue // aborted / failed requests
			}
			c := tbl.Of(u)
			m := models[u.Model]
			if m == nil {
				m = &ModelRow{Model: u.Model, PriceKey: c.Key, Priced: c.Priced, Logged: c.Logged}
				models[u.Model] = m
			}
			req := u.Requests
			if req == 0 {
				req = 1
			}
			m.Requests += req
			m.Tokens.add(u)
			m.USD += c.USD
			a.Requests += req
			a.Tokens.add(u)
			a.USD += c.USD
			if !c.Priced {
				a.UnpricedToks += u.Total()
			}
			if c.FastUnpriced {
				a.FastNoPrice += req
			}
			if sid := SubFor(cat, a.ID, u.Provider, u.Model); sid != "" {
				subValue[sid] += c.USD
				if l := subAgents[sid]; len(l) == 0 || l[len(l)-1] != a.Name {
					subAgents[sid] = append(l, a.Name)
				}
			}
			if u.Session != "" {
				sessions[u.Session] = true
			}
			days[u.Time.Local().Format("2006-01-02")] = true
			if a.First.IsZero() || u.Time.Before(a.First) {
				a.First = u.Time
			}
			if u.Time.After(a.Last) {
				a.Last = u.Time
			}
		}
		a.Sessions, a.ActiveDays = len(sessions), len(days)
		for _, m := range models {
			a.Models = append(a.Models, m)
		}
		sort.Slice(a.Models, func(i, j int) bool {
			if a.Models[i].USD != a.Models[j].USD {
				return a.Models[i].USD > a.Models[j].USD
			}
			return a.Models[i].Tokens.Total() > a.Models[j].Tokens.Total()
		})
		if len(d.Usage) > 0 || a.Err != "" {
			r.Agents = append(r.Agents, a)
			byAgent[a.ID] = a
		}
	}
	sort.SliceStable(r.Agents, func(i, j int) bool { return r.Agents[i].USD > r.Agents[j].USD })

	for i := range cat.Subscriptions {
		s := &cat.Subscriptions[i]
		row := &SubRow{ID: s.ID, Name: s.Name, Billing: s.Billing, Note: s.Note}
		row.Agents = subAgents[s.ID]
		row.ValueUSD = subValue[s.ID]
		used := len(row.Agents) > 0
		ch, has := chosen[s.ID]
		if !used && !has {
			continue
		}
		row.MonthlyUSD = row.ValueUSD * scale
		r.AllValue += row.MonthlyUSD
		if has {
			row.HasPlan = true
			row.Plan, row.PlanSource, row.FeeUSD, row.Billing = ch.Plan.Name, ch.Source, ch.Plan.USD, ch.Billing()
			if row.FeeUSD > 0 {
				row.Return = row.MonthlyUSD / row.FeeUSD
				r.TotalFee += row.FeeUSD
				r.TotalValue += row.MonthlyUSD
			}
		}
		if row.Billing != "byok" && row.Billing != "api" {
			for _, p := range s.Plans {
				if p.USD > 0 && p.Billing == "" {
					row.Alts = append(row.Alts, Alt{Plan: p.Name, USD: p.USD, Return: row.MonthlyUSD / p.USD})
				}
			}
		}
		r.Subs = append(r.Subs, row)
	}
	sort.SliceStable(r.Subs, func(i, j int) bool { return r.Subs[i].MonthlyUSD > r.Subs[j].MonthlyUSD })
	if r.TotalFee > 0 {
		r.Return = r.TotalValue / r.TotalFee
	}
	return r
}

// SubFor picks the subscription that pays for one usage record. Most agents
// map one-to-one; opencode is a router, so its usage belongs to opencode Go
// only through opencode's own providers, to Copilot through the Copilot
// provider, and is your own API spend otherwise. ZCode likewise bills the GLM
// Coding Plan only through Z.ai's own providers.
func SubFor(cat *plans.Catalog, agent, provider, model string) string {
	if agent == "zcode" {
		if collect.ZaiProvider(provider, model) {
			return "zai"
		}
		return "byok"
	}
	if agent == "opencode" {
		p := strings.ToLower(provider)
		switch {
		case strings.HasPrefix(p, "opencode"):
			return "opencode"
		case strings.Contains(p, "copilot"):
			return "copilot"
		default:
			return "byok"
		}
	}
	if s := cat.ForAgent(agent); s != nil {
		return s.ID
	}
	return ""
}
