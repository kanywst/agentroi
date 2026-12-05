package collect

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
)

// zcode reads Z.ai's ZCode ledger at ${ZCODE_HOME:-~/.zcode}/cli/db/db.sqlite,
// table model_usage, completed rows only. input_tokens includes cache reads
// and cache creation, so both are taken out. The session table is not read:
// it only adds the project directory.
type zcode struct{}

func (zcode) Name() string    { return "zcode" }
func (zcode) Display() string { return "ZCode" }

func (zcode) Paths(o Options) []string {
	roots := envRoots("ZCODE_HOME")
	if len(roots) == 0 {
		roots = []string{filepath.Join(o.Home, ".zcode")}
	}
	var c []string
	for _, r := range roots {
		c = append(c, filepath.Join(r, "cli", "db", "db.sqlite"))
	}
	return existing(c...)
}

// ZaiProvider reports whether a ZCode provider id is Z.ai's own service (the
// coding plan) rather than a provider the user configured with their own key.
// Older rows have no provider; their GLM models were served by Z.ai.
func ZaiProvider(provider, model string) bool {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "" {
		return strings.HasPrefix(strings.ToLower(model), "glm-")
	}
	switch p {
	case "zai", "z.ai", "zai-coding-plan", "builtin:zai-coding-plan", "builtin:bigmodel-coding-plan":
		return true
	}
	return strings.HasPrefix(p, "account:zai-") || strings.HasPrefix(p, "builtin:zai-")
}

func (z zcode) Collect(o Options) ([]Usage, error) {
	var out []Usage
	var errs []error
	seen := map[string]bool{}
	for _, db := range z.Paths(o) {
		cols, err := sqliteJSON(db, "SELECT name FROM pragma_table_info('model_usage')")
		if err != nil {
			errs = append(errs, err)
			continue
		}
		has := map[string]bool{}
		for _, c := range cols {
			var n string
			_ = json.Unmarshal(c["name"], &n)
			has[n] = true
		}
		if !has["started_at"] || !has["input_tokens"] {
			continue
		}
		opt := func(c string) string {
			if has[c] {
				return "COALESCE(" + c + ", 0)"
			}
			return "0"
		}
		prov := "''"
		if has["provider_id"] {
			prov = "COALESCE(provider_id, '')"
		}
		q := `SELECT id, session_id, started_at, model_id, ` + prov + ` AS provider,
			COALESCE(input_tokens, 0) AS i, COALESCE(output_tokens, 0) AS o,
			` + opt("cache_read_input_tokens") + ` AS cr, ` + opt("cache_creation_input_tokens") + ` AS cw
			FROM model_usage WHERE status = 'completed'`
		if !o.Since.IsZero() {
			q += " AND started_at >= " + strconv.FormatInt(o.Since.UnixMilli(), 10)
		}
		rows, err := sqliteJSON(db, q)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, r := range rows {
			var id, session, model, provider string
			var started, in, outTok, cr, cw int64
			_ = json.Unmarshal(r["id"], &id)
			_ = json.Unmarshal(r["session_id"], &session)
			_ = json.Unmarshal(r["model_id"], &model)
			_ = json.Unmarshal(r["provider"], &provider)
			_ = json.Unmarshal(r["started_at"], &started)
			_ = json.Unmarshal(r["i"], &in)
			_ = json.Unmarshal(r["o"], &outTok)
			_ = json.Unmarshal(r["cr"], &cr)
			_ = json.Unmarshal(r["cw"], &cw)
			t := unixMilli(started)
			if id == "" || strings.TrimSpace(model) == "" || !o.in(t) {
				continue
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			in = nonNeg(in)
			cr = min(nonNeg(cr), in)
			cw = min(nonNeg(cw), in-cr)
			u := Usage{
				Agent: z.Name(), Model: strings.TrimSpace(model), Provider: provider, Time: t,
				Input: in - cr - cw, Output: nonNeg(outTok), CacheRead: cr, CacheWrite5m: cw, Session: session,
			}
			if ZaiProvider(provider, model) {
				// Z.ai bills what ZCode labels cache creation at the plain
				// input rate (it is new content), so price it as input.
				u.Input, u.CacheWrite5m = u.Input+cw, 0
			}
			if u.Total() > 0 {
				out = append(out, u)
			}
		}
	}
	if len(out) == 0 && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}
