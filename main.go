// Command agentroi estimates whether your AI coding-agent subscriptions pay for
// themselves: it reads the agents' local logs, prices the tokens at
// pay-as-you-go API rates, and divides by what you pay each month.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/kanywst/agentroi/internal/collect"
	"github.com/kanywst/agentroi/internal/history"
	"github.com/kanywst/agentroi/internal/plans"
	"github.com/kanywst/agentroi/internal/pricing"
	"github.com/kanywst/agentroi/internal/report"
)

var version = "dev"

func init() {
	// `go install ...@v0.1.0` has no ldflags; take the module version instead.
	if version == "dev" {
		if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
			version = bi.Main.Version
		}
	}
}

const usage = `agentroi — are your AI agent subscriptions paying off?

Usage:
  agentroi [flags]                 report for the last 30 days
  agentroi set SUB=PLAN ...        remember your plans (e.g. claude=max-5x chatgpt=plus copilot=pro)
  agentroi plans                   list known subscriptions, plans and prices
  agentroi agents                  show which agents were found and where
  agentroi history                 the return month by month, kept after the agents delete old logs
  agentroi statusline              Claude Code status line: records its rate limits, prints the return
  agentroi prices update           refresh API prices from LiteLLM
  agentroi version

Flags:
`

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "agentroi:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "set":
			return cmdSet(args[1:], out)
		case "plans":
			return cmdPlans(out)
		case "agents":
			return cmdAgents(out)
		case "history":
			return cmdHistory(args[1:], out)
		case "statusline":
			return cmdStatusline(os.Stdin, out)
		case "prices":
			if len(args) > 1 && args[1] == "update" {
				return cmdPricesUpdate(out)
			}
			return errors.New("usage: agentroi prices update")
		case "version", "--version", "-v":
			fmt.Fprintln(out, "agentroi", version)
			return nil
		}
	}

	fs := flag.NewFlagSet("agentroi", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), usage); fs.PrintDefaults() }
	days := fs.Int("days", 30, "look back this many days")
	month := fs.String("month", "", "calendar month instead of --days (YYYY-MM, or \"last\")")
	sinceS := fs.String("since", "", "start date YYYY-MM-DD (overrides --days)")
	untilS := fs.String("until", "", "end date YYYY-MM-DD, exclusive (default: now)")
	var planFlags multi
	fs.Var(&planFlags, "plan", "plan for this run, SUB=PLAN or SUB=USD (repeatable; overrides config)")
	only := fs.String("agent", "", "only these agents (comma-separated ids, see `agentroi agents`)")
	asJSON := fs.Bool("json", false, "machine-readable output")
	detail := fs.Bool("detail", false, "every model, and the other-plan comparison for every subscription")
	lang := fs.String("lang", "", "en or ja (default: from $LANG)")
	noColor := fs.Bool("no-color", false, "disable colors")
	priceFile := fs.String("prices", "", "extra price file (LiteLLM-style JSON with a \"models\" object) to override prices")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unknown command %q (try agentroi -h)", fs.Arg(0))
	}

	now := time.Now()
	until := now
	since := now.AddDate(0, 0, -*days)
	if *month != "" {
		var m time.Time
		if *month == "last" {
			m = time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.Local)
		} else {
			var err error
			if m, err = time.ParseInLocation("2006-01", *month, time.Local); err != nil {
				return fmt.Errorf("--month: %w", err)
			}
		}
		since, until = m, m.AddDate(0, 1, 0)
		if until.After(now) {
			until = now
		}
	}
	if *sinceS != "" {
		t, err := time.ParseInLocation("2006-01-02", *sinceS, time.Local)
		if err != nil {
			return fmt.Errorf("--since: %w", err)
		}
		since = t
	}
	if *untilS != "" {
		t, err := time.ParseInLocation("2006-01-02", *untilS, time.Local)
		if err != nil {
			return fmt.Errorf("--until: %w", err)
		}
		until = t
	}
	if until.After(now) {
		until = now // a future end date would dilute the monthly pace
	}
	if !until.After(since) {
		return errors.New("empty window: --until must be after --since")
	}

	tbl, err := pricing.Load(*priceFile)
	if err != nil {
		return fmt.Errorf("prices: %w", err)
	}
	cat, err := plans.Load()
	if err != nil {
		return err
	}

	want, err := agentFilter(*only)
	if err != nil {
		return err
	}
	data := gather(collect.Options{Since: since, Until: until, Home: home(), QuotaLog: collect.QuotaLogPath()}, want)

	chosen, err := choosePlans(cat, planFlags)
	if err != nil {
		return err
	}
	if len(want) > 0 {
		// Only the subscriptions that cover a selected agent count toward
		// the headline; opencode can also bill Copilot or your own keys.
		keep := map[string]bool{}
		for a := range want {
			if s := cat.ForAgent(a); s != nil {
				keep[s.ID] = true
			}
			if a == "opencode" {
				keep["copilot"], keep["byok"] = true, true
			}
		}
		for id := range chosen {
			if !keep[id] {
				delete(chosen, id)
			}
		}
	}
	rep := report.Build(data, tbl, cat, chosen, since, until)
	if len(want) == 0 {
		// Keep the per-day values for `agentroi history`, and the headline
		// for the status line. A cache failure is not worth failing the report.
		hs := history.Load(history.Path())
		hs.Merge(wholeDays(rep.Daily, since, until, now), now)
		if *days == 30 && *month == "" && *sinceS == "" && *untilS == "" && len(planFlags) == 0 {
			hs.Last = &history.Last{At: now, Return: rep.Return, ValueUSD: rep.TotalValue, FeeUSD: rep.TotalFee}
		}
		_ = hs.Save(history.Path())
	}

	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	st := report.Style{
		Color:  !*noColor && os.Getenv("NO_COLOR") == "" && isTTY(out),
		JA:     *lang == "ja" || (*lang == "" && strings.HasPrefix(os.Getenv("LANG"), "ja")),
		Detail: *detail,
	}
	report.Text(out, rep, st)
	return nil
}

func home() string {
	h, _ := os.UserHomeDir()
	return h
}

func isTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// agentFilter parses --agent and rejects unknown ids.
func agentFilter(only string) (map[string]bool, error) {
	known := map[string]bool{}
	var ids []string
	for _, c := range collect.All() {
		known[c.Name()] = true
		ids = append(ids, c.Name())
	}
	want := map[string]bool{}
	for _, a := range strings.Split(only, ",") {
		if a = strings.TrimSpace(a); a == "" {
			continue
		}
		if !known[a] {
			return nil, fmt.Errorf("--agent: unknown agent %q (have: %s)", a, strings.Join(ids, ", "))
		}
		want[a] = true
	}
	return want, nil
}

func gather(o collect.Options, want map[string]bool) []report.AgentData {
	var cs []collect.Collector
	for _, c := range collect.All() {
		if len(want) > 0 && !want[c.Name()] {
			continue
		}
		if len(c.Paths(o)) == 0 {
			continue
		}
		cs = append(cs, c)
	}
	res := make([]report.AgentData, len(cs))
	var wg sync.WaitGroup
	for i, c := range cs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u, err := c.Collect(o)
			res[i] = report.AgentData{C: c, Usage: u, Err: err}
		}()
	}
	wg.Wait()
	byAgent := map[string][]collect.Quota{}
	for _, q := range collect.TakeQuotas() {
		byAgent[q.Agent] = append(byAgent[q.Agent], q)
	}
	for i := range res {
		res[i].Quotas = byAgent[res[i].C.Name()]
	}
	return res
}

// choosePlans merges, lowest priority first: auto-detected, config, flags.
func choosePlans(cat *plans.Catalog, flags []string) (map[string]plans.Choice, error) {
	chosen := map[string]plans.Choice{}
	if ch, ok := cat.FromCodex(collect.CodexPlan); ok {
		chosen[ch.Sub.ID] = ch
	}
	cfg, err := plans.ReadConfig(plans.ConfigPath())
	if err != nil {
		return nil, err
	}
	for k, v := range cfg.Plans {
		ch, err := cat.Parse(k + "=" + v)
		if err != nil {
			return nil, fmt.Errorf("config %s: %w", plans.ConfigPath(), err)
		}
		chosen[ch.Sub.ID] = ch
	}
	for _, f := range flags {
		ch, err := cat.Parse(f)
		if err != nil {
			return nil, err
		}
		chosen[ch.Sub.ID] = ch
	}
	return chosen, nil
}

func cmdSet(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: agentroi set SUB=PLAN ... (e.g. claude=max-5x chatgpt=plus; SUB=unset to remove, SUB=none for no subscription)")
	}
	cat, err := plans.Load()
	if err != nil {
		return err
	}
	path := plans.ConfigPath()
	cfg, err := plans.ReadConfig(path)
	if err != nil {
		return err
	}
	if cfg.Plans == nil {
		cfg.Plans = map[string]string{}
	}
	for _, a := range args {
		k, v, _ := strings.Cut(a, "=")
		if strings.TrimSpace(v) == "unset" || strings.TrimSpace(v) == "" {
			if s := cat.Sub(k); s != nil {
				delete(cfg.Plans, s.ID)
				fmt.Fprintf(out, "%s: unset\n", s.ID)
				continue
			}
		}
		ch, err := cat.Parse(a)
		if err != nil {
			return err
		}
		val := ch.Plan.ID
		if ch.Plan.ID == "custom" {
			val = fmt.Sprintf("%g", ch.Plan.USD)
		}
		cfg.Plans[ch.Sub.ID] = val
		fmt.Fprintf(out, "%s: %s ($%g/mo)\n", ch.Sub.ID, ch.Plan.Name, ch.Plan.USD)
	}
	if err := plans.WriteConfig(path, cfg); err != nil {
		return err
	}
	shown := path
	if rel, err := filepath.Rel(home(), path); err == nil && !strings.HasPrefix(rel, "..") {
		shown = "~/" + rel
	}
	fmt.Fprintln(out, "saved", shown)
	return nil
}

func cmdPlans(out io.Writer) error {
	cat, err := plans.Load()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Plans as of %s (USD/month). Use: agentroi set SUB=PLAN, or SUB=<usd> for anything else.\n\n", cat.AsOf)
	for _, s := range cat.Subscriptions {
		fmt.Fprintf(out, "%-10s %s [%s] — agents: %s\n", s.ID, s.Name, s.Billing, strings.Join(s.Agents, ", "))
		for _, p := range s.Plans {
			alias := ""
			if len(p.Aliases) > 0 {
				alias = " (also: " + strings.Join(p.Aliases, ", ") + ")"
			}
			fmt.Fprintf(out, "    %-15s %-22s $%g%s\n", p.ID, p.Name, p.USD, alias)
		}
		if s.Note != "" {
			fmt.Fprintf(out, "    note: %s\n", s.Note)
		}
		if s.Source != "" {
			fmt.Fprintf(out, "    source: %s\n", s.Source)
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintln(out, "Not counted (no local token data):")
	for _, n := range cat.NoLocalData {
		fmt.Fprintf(out, "    %-26s %s\n", n.Name, n.Note)
	}
	return nil
}

func cmdAgents(out io.Writer) error {
	o := collect.Options{Home: home()}
	h := home()
	for _, c := range collect.All() {
		paths := c.Paths(o)
		mark := "  "
		if len(paths) > 0 {
			mark = "✓ "
		}
		for i, p := range paths {
			if rel, err := filepath.Rel(h, p); err == nil && !strings.HasPrefix(rel, "..") {
				paths[i] = "~/" + rel
			}
		}
		where := strings.Join(paths, ", ")
		if where == "" {
			where = "(not found)"
		}
		fmt.Fprintf(out, "%s%-12s %-28s %s\n", mark, c.Name(), c.Display(), where)
	}
	return nil
}

func cmdPricesUpdate(out io.Writer) error {
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(pricing.LiteLLMURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", pricing.LiteLLMURL, resp.Status)
	}
	b, n, err := pricing.Trim(resp.Body)
	if err != nil {
		return err
	}
	path := pricing.CachePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "updated %d model prices -> %s\n", n, path)
	return nil
}

func cmdHistory(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("agentroi history", flag.ContinueOnError)
	var planFlags multi
	fs.Var(&planFlags, "plan", "plan for this run, SUB=PLAN or SUB=USD (repeatable; overrides config)")
	asJSON := fs.Bool("json", false, "machine-readable output")
	lang := fs.String("lang", "", "en or ja (default: from $LANG)")
	noColor := fs.Bool("no-color", false, "disable colors")
	priceFile := fs.String("prices", "", "extra price file to override prices")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	tbl, err := pricing.Load(*priceFile)
	if err != nil {
		return fmt.Errorf("prices: %w", err)
	}
	cat, err := plans.Load()
	if err != nil {
		return err
	}
	now := time.Now()
	// Every log still on disk, then the cache for the days that are gone.
	data := gather(collect.Options{Until: now, Home: home()}, nil)
	chosen, err := choosePlans(cat, planFlags)
	if err != nil {
		return err
	}
	rep := report.Build(data, tbl, cat, chosen, now.AddDate(-10, 0, 0), now)
	hs := history.Load(history.Path())
	hs.Merge(rep.Daily, now)
	_ = hs.Save(history.Path())

	fees := map[string]float64{}
	for id, ch := range chosen {
		if b := ch.Billing(); b != "byok" && b != "api" && ch.Plan.USD > 0 {
			fees[id] = ch.Plan.USD
		}
	}
	rows := report.HistoryRows(hs.Months(now), fees, now)
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	}
	report.History(out, rows, report.Style{
		Color: !*noColor && os.Getenv("NO_COLOR") == "" && isTTY(out),
		JA:    *lang == "ja" || (*lang == "" && strings.HasPrefix(os.Getenv("LANG"), "ja")),
	})
	return nil
}

// cmdStatusline is meant for Claude Code's statusLine setting. Claude Code
// passes its rate limits on stdin and nowhere else, so this records them for
// the report, then prints one line from the last report and the limits.
func cmdStatusline(in io.Reader, out io.Writer) error {
	// This runs after every message in Claude Code. It never fails: a schema
	// change or an unwritable cache must not blank the status line.
	b, _ := io.ReadAll(io.LimitReader(in, 1<<20))
	qs, _ := collect.ParseStatus(b, time.Now())
	_ = collect.AppendQuotaLog(collect.QuotaLogPath(), qs)
	var parts []string
	if last := history.Load(history.Path()).Last; last != nil && last.FeeUSD > 0 {
		parts = append(parts, fmt.Sprintf("roi %.1fx", last.Return))
	}
	for _, q := range qs {
		label := "5h"
		if q.Window >= 24*time.Hour {
			label = "7d"
		}
		parts = append(parts, fmt.Sprintf("%s %.0f%%", label, q.UsedPct))
	}
	fmt.Fprintln(out, strings.Join(parts, " · "))
	return nil
}

// wholeDays keeps the days the window covers from midnight to midnight, plus
// today. A day cut by the window's start holds only part of its usage, and
// merging it would overwrite the complete day an earlier run cached.
func wholeDays(daily map[string]map[string]float64, since, until, now time.Time) map[string]map[string]float64 {
	today := now.Format("2006-01-02")
	out := map[string]map[string]float64{}
	for d, v := range daily {
		start, err := time.ParseInLocation("2006-01-02", d, time.Local)
		if err != nil {
			continue
		}
		if d == today && !until.Before(now) && !start.Before(since) || !start.Before(since) && !start.AddDate(0, 0, 1).After(until) {
			out[d] = v
		}
	}
	return out
}
