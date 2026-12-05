package report

import (
	"fmt"
	"io"
	"math"
	"time"

	"github.com/kanywst/agentroi/internal/history"
)

// HistoryRow is one month: the API value of every subscription, and the
// return against the fees of the plans set today.
type HistoryRow struct {
	history.Month
	FeeUSD   float64 `json:"fee_usd"`
	PaidUSD  float64 `json:"value_usd_with_fee"` // value of the subscriptions that have a fee
	Return   float64 `json:"return"`
	PaceUSD  float64 `json:"pace_usd,omitempty"` // in-progress month, scaled to a full month
	PaceRet  float64 `json:"pace_return,omitempty"`
	DaysInMo int     `json:"days_in_month"`
}

// HistoryRows applies today's fees (subscription id -> USD/month) to each month.
func HistoryRows(months []history.Month, fees map[string]float64, now time.Time) []HistoryRow {
	var fee float64
	for _, f := range fees {
		fee += f
	}
	var out []HistoryRow
	for _, m := range months {
		r := HistoryRow{Month: m, FeeUSD: fee}
		t, _ := time.ParseInLocation("2006-01", m.Month, time.Local)
		r.DaysInMo = t.AddDate(0, 1, -1).Day()
		for sub, v := range m.Value {
			if fees[sub] > 0 {
				r.PaidUSD += v
			}
		}
		if fee > 0 {
			r.Return = r.PaidUSD / fee
		}
		if m.Partly {
			elapsed := now.Sub(t).Hours() / 24
			if elapsed > 0 {
				r.PaceUSD = m.Total * float64(r.DaysInMo) / elapsed
				if fee > 0 {
					r.PaceRet = r.PaidUSD * float64(r.DaysInMo) / elapsed / fee
				}
			}
		}
		out = append(out, r)
	}
	return out
}

// History writes the month-by-month table.
func History(w io.Writer, rows []HistoryRow, st Style) {
	p := func(format string, a ...any) { fmt.Fprintf(w, format, a...) }
	dim := func(s string) string { return st.c("2", s) }
	p("%s  %s\n\n", st.c("1", "agentroi history"), dim(st.t("API value per calendar month, against the plans you have set today",
		"暦月ごとの API 換算を、いま設定しているプランの月額で割る")))
	if len(rows) == 0 {
		p("%s\n", st.t("No usage found.", "利用ログが見つからない。"))
		return
	}
	maxRet := 0.0
	for _, r := range rows {
		maxRet = math.Max(maxRet, math.Max(r.Return, r.PaceRet))
	}
	p("  %s %s %s %s  %s\n", dim(pad(st.t("month", "月"), 9)), dim(lpad(st.t("days", "稼働日"), 6)),
		dim(lpad(st.t("API value", "API 換算"), 11)), dim(lpad(st.t("fee", "月額"), 7)), dim(st.t("return", "効果")))
	for _, r := range rows {
		ret := dim("-")
		if r.FeeUSD > 0 && r.PaidUSD > 0 {
			_, color := verdict(st, r.Return)
			ret = st.c(color, lpad(mult(r.Return), 6)+" "+bar(r.Return, maxRet, 16))
		}
		month := r.Month.Month
		if r.Partly {
			month += "*"
		}
		p("  %s %s %s %s  %s\n", pad(month, 9), lpad(fmt.Sprint(r.Days), 6), lpad(usd(r.Total), 11), lpad(usd(r.FeeUSD), 7), ret)
		if r.Partly && r.PaceUSD > 0 {
			line := st.t("so far; at this pace ", "途中。このペースなら ") + usd(r.PaceUSD)
			if r.FeeUSD > 0 {
				line += " → " + mult(r.PaceRet)
			}
			p("  %s\n", dim("  ↳ "+line))
		}
	}
	p("\n%s\n", dim(st.t("Months before your oldest log come from agentroi's own cache of earlier runs. Fees are today's plans, not what you paid then.",
		"いちばん古いログより前の月は、agentroi が過去の実行で残したキャッシュから出している。月額はいまのプランで、当時の支払いではない。")))
}
