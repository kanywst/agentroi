package report

import (
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"
)

// Style controls terminal output.
type Style struct {
	Color  bool
	JA     bool
	Detail bool // per-model rows
}

func (s Style) c(code, txt string) string {
	if !s.Color {
		return txt
	}
	return "\x1b[" + code + "m" + txt + "\x1b[0m"
}

func (s Style) t(en, ja string) string {
	if s.JA {
		return ja
	}
	return en
}

// width counts terminal cells: CJK runes are two cells wide.
func width(s string) int {
	n := 0
	for _, r := range s {
		switch {
		case r >= 0x1100 && (r <= 0x115f || (r >= 0x2e80 && r <= 0xa4cf) || (r >= 0xac00 && r <= 0xd7a3) || (r >= 0xf900 && r <= 0xfaff) || (r >= 0xfe30 && r <= 0xfe4f) || (r >= 0xff00 && r <= 0xff60) || (r >= 0xffe0 && r <= 0xffe6)):
			n += 2
		default:
			n++
		}
	}
	return n
}

func pad(s string, w int) string {
	if d := w - width(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

func lpad(s string, w int) string {
	if d := w - width(s); d > 0 {
		return strings.Repeat(" ", d) + s
	}
	return s
}

func usd(v float64) string {
	switch {
	case v == 0:
		return "$0"
	case v < 10:
		return fmt.Sprintf("$%.2f", v)
	default:
		return "$" + commas(int64(math.Round(v)))
	}
}

func commas(n int64) string {
	s := fmt.Sprint(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func tok(n int64) string {
	f := float64(n)
	switch {
	case f >= 1e9:
		return fmt.Sprintf("%.2fB", f/1e9)
	case f >= 1e6:
		return fmt.Sprintf("%.1fM", f/1e6)
	case f >= 1e3:
		return fmt.Sprintf("%.1fK", f/1e3)
	}
	return fmt.Sprint(n)
}

func mult(x float64) string {
	switch {
	case x >= 100:
		return fmt.Sprintf("%.0fx", x)
	case x >= 10:
		return fmt.Sprintf("%.1fx", x)
	}
	return fmt.Sprintf("%.2fx", x)
}

func pct(x float64) string { return commas(int64(math.Round(x*100))) + "%" }

// big renders s (digits , . % x $) in a 5-row block font.
var glyphs = map[rune][5]string{
	'0': {"█████", "█   █", "█   █", "█   █", "█████"},
	'1': {"  ██ ", "   █ ", "   █ ", "   █ ", "  ███"},
	'2': {"█████", "    █", "█████", "█    ", "█████"},
	'3': {"█████", "    █", " ████", "    █", "█████"},
	'4': {"█   █", "█   █", "█████", "    █", "    █"},
	'5': {"█████", "█    ", "█████", "    █", "█████"},
	'6': {"█████", "█    ", "█████", "█   █", "█████"},
	'7': {"█████", "    █", "   █ ", "  █  ", "  █  "},
	'8': {"█████", "█   █", "█████", "█   █", "█████"},
	'9': {"█████", "█   █", "█████", "    █", "█████"},
	',': {"  ", "  ", "  ", " █", "█ "},
	'.': {"  ", "  ", "  ", "  ", "█ "},
	'%': {"█   █", "   █ ", "  █  ", " █   ", "█   █"},
	'x': {"     ", "█   █", " ███ ", " ███ ", "█   █"},
	'$': {" ███ ", "█ █  ", " ███ ", "  █ █", " ███ "},
}

func big(s string) [5]string {
	var rows [5]string
	for _, r := range s {
		g, ok := glyphs[r]
		if !ok {
			continue
		}
		for i := range rows {
			rows[i] += g[i] + " "
		}
	}
	return rows
}

func bar(x, max float64, w int) string {
	if max <= 0 || x <= 0 {
		return ""
	}
	n := int(math.Round(x / max * float64(w)))
	if n < 1 {
		n = 1
	}
	return strings.Repeat("█", n)
}

func verdict(st Style, ret float64) (string, string) {
	switch {
	case ret >= 10:
		return st.t("absolutely paying off", "元取りまくり"), "1;32"
	case ret >= 3:
		return st.t("well worth it", "余裕で元が取れてる"), "32"
	case ret >= 1:
		return st.t("paying for itself", "元は取れてる"), "33"
	case ret > 0:
		return st.t("not paying off yet: API would be cheaper", "元が取れてない: API 従量の方が安い"), "31"
	}
	return "", "0"
}

// Text writes the human report.
func Text(w io.Writer, r *Report, st Style) {
	p := func(format string, a ...any) { fmt.Fprintf(w, format, a...) }
	dim := func(s string) string { return st.c("2", s) }

	p("%s  %s\n", st.c("1", "agentroi"), dim(st.t("— are your AI agent subscriptions paying off?", "— AI エージェントのサブスク、元取れてる?")))
	p("%s\n\n", dim(fmt.Sprintf("%s %s → %s (%.0f %s)", st.t("window", "期間"),
		r.Since.Local().Format("2006-01-02"), r.Until.Local().Format("2006-01-02"), r.Days, st.t("days", "日"))))

	if len(r.Agents) == 0 {
		p("%s\n", st.t("No local agent usage found in this window.", "この期間のエージェント利用ログが見つからない。"))
		return
	}

	// Headline.
	if r.TotalFee > 0 {
		label, color := verdict(st, r.Return)
		for _, row := range big(pct(r.Return)) {
			p("  %s\n", st.c(color, row))
		}
		p("\n  %s %s  %s  %s %s   %s\n\n",
			st.t("API value", "API 換算"), st.c("1", usd(r.TotalValue)+st.t("/mo", "/月")),
			dim("÷"),
			st.t("you pay", "支払い"), st.c("1", usd(r.TotalFee)+st.t("/mo", "/月")),
			st.c(color, "→ "+mult(r.Return)+"  "+label))
	} else {
		for _, row := range big("$" + commas(int64(math.Round(r.AllValue)))) {
			p("  %s\n", st.c("1;36", row))
		}
		p("\n  %s %s\n", st.t("API-equivalent value:", "API 換算の価値:"), st.c("1", usd(r.AllValue)+st.t("/mo", "/月")))
		p("  %s\n\n", dim(st.t("Tell agentroi your plans to get a return: agentroi set claude=max-5x chatgpt=plus",
			"プランを教えると何%元が取れてるか出る: agentroi set claude=max-5x chatgpt=plus")))
	}

	// Subscriptions.
	p("%s\n", st.c("1", st.t("SUBSCRIPTIONS", "サブスク")))
	maxRet := 0.0
	for _, s := range r.Subs {
		maxRet = math.Max(maxRet, s.Return)
	}
	p("  %s %s %s %s  %s\n", dim(pad(st.t("subscription", "サブスク"), 22)), dim(pad(st.t("plan", "プラン"), 22)),
		dim(lpad(st.t("fee/mo", "月額"), 8)), dim(lpad(st.t("API value/mo", "API 換算/月"), 13)), dim(st.t("return", "効果")))
	for _, s := range r.Subs {
		plan := st.t("unknown", "未設定")
		if s.HasPlan {
			plan = s.Plan
			if s.PlanSource != "" {
				plan += " (" + s.PlanSource + ")"
			}
		}
		fee := "-"
		if s.HasPlan {
			fee = usd(s.FeeUSD)
		}
		ret := ""
		switch {
		case s.Billing == "byok" || s.Billing == "api":
			ret = dim(st.t("pay-per-token: this is your spend", "従量課金: これが実費"))
		case s.Return > 0:
			_, color := verdict(st, s.Return)
			ret = st.c(color, lpad(mult(s.Return), 6)+" "+pct(s.Return)) + " " + st.c(color, bar(s.Return, maxRet, 16))
		case !s.HasPlan:
			ret = dim(st.t("set a plan to see", "プランを設定すると出る"))
		case s.FeeUSD == 0:
			ret = dim(st.t("free plan: all upside", "無料プラン: 丸得"))
		}
		p("  %s %s %s %s  %s\n", pad(s.Name, 22), pad(plan, 22), lpad(fee, 8), lpad(usd(s.MonthlyUSD), 13), ret)
		if s.Billing == "credits" && s.HasPlan {
			p("  %s\n", dim("  ↳ "+st.t("credits are billed at API rates since 2026-06: value past the included credits is overage on your bill, not a bonus", "2026-06 から AI credits を API 単価で消費: 付属クレジットを超えた分は得ではなく追加請求")))
		}
		if len(s.Quota) > 0 {
			var parts []string
			for _, q := range s.Quota {
				parts = append(parts, fmt.Sprintf("%s %s %s, %s %s", q.Window, st.t("peak", "最大"), pctN(q.Peak), st.t("latest", "直近"), pctN(q.Latest)))
			}
			line := "  ↳ " + st.t("limits used: ", "利用枠: ") + strings.Join(parts, " · ")
			if maxPeak(s.Quota) >= 100 {
				p("  %s\n", st.c("33", line+st.t("  (hit the limit)", "  (上限に到達)")))
			} else {
				p("  %s\n", dim(line))
			}
		}
		if f := s.Fit; f != nil {
			var parts []string
			for _, r := range f.Plans {
				parts = append(parts, fmt.Sprintf("%s %s", r.Plan, pctN(r.PeakPct)))
			}
			since := f.Since.Local().Format("2006-01-02")
			p("  %s\n", dim("  ↳ "+st.t("weekly peak since "+since+", on each plan: ", since+" 以降の週の最大をプランごとに換算: ")+strings.Join(parts, " · ")))
			p("  %s\n", fitVerdict(st, s, f))
		}
		if len(s.Alts) > 0 && (!s.HasPlan || st.Detail) {
			var parts []string
			for _, a := range s.Alts {
				parts = append(parts, fmt.Sprintf("%s %s → %s", a.Plan, usd(a.USD), mult(a.Return)))
			}
			p("  %s\n", dim("  ↳ "+st.t("if on: ", "もし: ")+strings.Join(parts, " · ")))
		}
	}
	p("\n")

	// Agents.
	p("%s\n", st.c("1", st.t("AGENTS", "エージェント")))
	p("  %s %s %s %s %s %s %s %s\n", dim(pad(st.t("agent", "エージェント"), 22)), dim(lpad(st.t("reqs", "リクエスト"), 10)),
		dim(lpad("input", 8)), dim(lpad("output", 8)), dim(lpad("cache r", 8)), dim(lpad("cache w", 8)),
		dim(lpad(st.t("days", "稼働日"), 6)), dim(lpad(st.t("API value", "API 換算"), 11)))
	for _, a := range r.Agents {
		if a.Err != "" && a.Requests == 0 {
			p("  %s %s\n", pad(a.Name, 22), st.c("33", "! "+a.Err))
			continue
		}
		p("  %s %s %s %s %s %s %s %s\n", pad(a.Name, 22), lpad(commas(a.Requests), 10),
			lpad(tok(a.Tokens.Input), 8), lpad(tok(a.Tokens.Output), 8), lpad(tok(a.Tokens.CacheRead), 8),
			lpad(tok(a.Tokens.CacheWrite), 8), lpad(fmt.Sprint(a.ActiveDays), 6), lpad(usd(a.USD), 11))
		show := a.Models
		if !st.Detail && len(show) > 3 {
			show = show[:3]
		}
		for _, m := range show {
			name := m.Model
			if utf8.RuneCountInString(name) > 30 {
				name = string([]rune(name)[:29]) + "…"
			}
			tag := ""
			switch {
			case m.PriceKey == "local":
				tag = st.t(" (local, $0)", " (ローカル, $0)")
			case m.Logged:
				tag = st.t(" (agent-logged cost)", " (エージェント記録の費用)")
			case !m.Priced:
				tag = st.c("33", st.t(" (no price)", " (単価不明)"))
			}
			p("  %s\n", dim(fmt.Sprintf("%s %s %s %s %s %s %s %s", pad("  "+name, 22), lpad(commas(m.Requests), 10),
				lpad(tok(m.Tokens.Input), 8), lpad(tok(m.Tokens.Output), 8), lpad(tok(m.Tokens.CacheRead), 8),
				lpad(tok(m.Tokens.CacheWrite), 8), lpad("", 6), lpad(usd(m.USD), 11)))+tag)
		}
		if !st.Detail && len(a.Models) > 3 {
			p("  %s\n", dim(fmt.Sprintf("  … +%d %s", len(a.Models)-3, st.t("more models (--detail)", "モデル (--detail で全部)"))))
		}
		if a.UnpricedToks > 0 {
			p("  %s\n", st.c("33", "  ! "+tok(a.UnpricedToks)+st.t(" tokens have no known price and count as $0 (pass --prices to add one)",
				" トークンは単価不明で $0 扱い (--prices で単価を足せる)")))
		}
		if a.FastNoPrice > 0 {
			p("  %s\n", st.c("33", "  ! "+commas(a.FastNoPrice)+st.t(" fast-mode requests priced at the standard rate (no fast price known): an underestimate",
				" 件の fast mode リクエストは fast 単価が不明なので通常単価で計算 (過小評価)")))
		}
	}
	p("\n")

	// Footnotes.
	p("%s\n", dim(st.t(
		fmt.Sprintf("API value = tokens × pay-as-you-go list price (LiteLLM, %s). Monthly = window pace × %.2f/%.0f days. Plans as of %s.", r.PricesAsOf, DaysPerMonth, r.Days, r.PlansAsOf),
		fmt.Sprintf("API 換算 = トークン × 従量課金の定価 (LiteLLM, %s)。月額換算 = 期間のペース × %.2f/%.0f 日。プラン価格は %s 時点。", r.PricesAsOf, DaysPerMonth, r.Days, r.PlansAsOf))))
	var none []string
	for _, n := range r.NoLocalData {
		none = append(none, n.Name)
	}
	p("%s\n", dim(st.t("Not counted (no local token data): ", "未集計 (ローカルに記録なし): ")+strings.Join(none, ", ")))
}

func pctN(x float64) string { return fmt.Sprintf("%.0f%%", x) }

func maxPeak(qs []QuotaRow) float64 {
	m := 0.0
	for _, q := range qs {
		m = math.Max(m, q.Peak)
	}
	return m
}

func fitVerdict(st Style, s *SubRow, f *Fit) string {
	var cheapest *FitRow
	for i := range f.Plans {
		if f.Plans[i].Plan == f.Cheapest {
			cheapest = &f.Plans[i]
		}
	}
	head := fmt.Sprintf("%.0f%%", f.Headroom)
	switch {
	case cheapest == nil:
		return st.c("33", "  → "+st.t("no plan keeps the weekly peak under "+head, "週の最大が "+head+" に収まるプランがない"))
	case cheapest.Current:
		return st.c("32", "  → "+st.t(s.Plan+" is the cheapest plan that fits", s.Plan+" が収まる中で一番安い"))
	case cheapest.USD < s.FeeUSD:
		save := usd(s.FeeUSD - cheapest.USD)
		return st.c("1;32", "  → "+st.t(cheapest.Plan+" would fit: save "+save+"/mo", cheapest.Plan+" で足りる: 月 "+save+" 浮く"))
	default:
		more := usd(cheapest.USD - s.FeeUSD)
		return st.c("33", "  → "+st.t("over "+head+" of the weekly limit: "+cheapest.Plan+" would fit (+"+more+"/mo)",
			"週の枠の "+head+" 超え: "+cheapest.Plan+" なら収まる (月 +"+more+")"))
	}
}
