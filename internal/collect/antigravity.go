package collect

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// antigravity reads Google Antigravity's per-conversation SQLite databases
// (~/.gemini/antigravity{,-cli,-ide,-backup,-acp}/conversations/*.db and
// ~/.config/antigravity/conversations). Usage is raw protobuf, decoded by
// field number; the layout follows the language server's own messages (as
// ccusage reads them):
//
//	gen_metadata.data          GeneratorMetadata: 1 ChatModelMetadata, 2 step indices
//	ChatModelMetadata          3 model enum, 4 usage, 9 start metadata (4 = created_at),
//	                           17 retry infos (2 = usage), 19/21 model name
//	steps.metadata             CortexStepMetadata: 1/8 created/completed_at, 9 usage,
//	                           24 model info (1 enum, 7 provider, 8/12 name), 28 retries
//	trajectory_metadata_blob   2 = a fallback timestamp for undated usage
//	ModelUsageStats            1 model, 2 input, 3 output (incl. thinking), 4 cache write,
//	                           5 cache read, 6 provider, 7 message id, 9 thinking,
//	                           10 visible output, 11 response id, 12 provider message id
//
// Input excludes cache. The same call can appear as a step, a generation and a
// retry, in one database or across copies of it, so records that share a
// response, message or step identity are merged.
type antigravity struct{}

func (antigravity) Name() string    { return "antigravity" }
func (antigravity) Display() string { return "Antigravity" }

func (antigravity) Paths(o Options) []string {
	var c []string
	if roots := envRoots("ANTIGRAVITY_DATA_DIR"); len(roots) > 0 {
		for _, r := range roots {
			if conv := filepath.Join(r, "conversations"); exists(conv) {
				c = append(c, conv)
			} else {
				c = append(c, r)
			}
		}
		return withDB(existing(c...))
	}
	for _, d := range []string{"antigravity", "antigravity-cli", "antigravity-ide", "antigravity-backup", "antigravity-acp"} {
		c = append(c, filepath.Join(o.Home, ".gemini", d, "conversations"))
	}
	c = append(c, filepath.Join(o.Home, ".config", "antigravity", "conversations"))
	return withDB(existing(c...))
}

// withDB keeps the directories holding a conversation database. Older
// Antigravity builds left opaque .pb files there instead, which agentroi cannot read.
func withDB(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		if m, _ := filepath.Glob(filepath.Join(d, "*.db")); len(m) > 0 {
			out = append(out, d)
		}
	}
	return out
}

type agEvent struct {
	u      Usage
	ids    []string
	direct bool // dated by its own record (not the conversation fallback)
}

func (a antigravity) Collect(o Options) ([]Usage, error) {
	var events []agEvent
	var errs []error
	for _, root := range a.Paths(o) {
		for _, db := range walk(root, func(_, base string) bool { return strings.HasSuffix(base, ".db") }) {
			if !o.modifiedSince(db) {
				continue
			}
			ev, err := agDatabase(db)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			events = append(events, ev...)
		}
	}
	var out []Usage
	for _, e := range agMerge(events) {
		if o.in(e.u.Time) {
			e.u.Agent = a.Name()
			out = append(out, e.u)
		}
	}
	if len(out) == 0 && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

// ------------------------------------------------------------- protobuf

type pbField struct {
	num   uint64
	wire  uint64
	v     uint64
	bytes []byte
}

func pbVarint(b []byte) (uint64, []byte, bool) {
	var v uint64
	for i := 0; i < 10 && i < len(b); i++ {
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i]&0x80 == 0 {
			return v, b[i+1:], true
		}
	}
	return 0, nil, false
}

var errPB = errors.New("malformed protobuf")

func pbDecode(b []byte) ([]pbField, error) {
	var out []pbField
	for len(b) > 0 {
		tag, rest, ok := pbVarint(b)
		if !ok || tag>>3 == 0 {
			return nil, errPB
		}
		f := pbField{num: tag >> 3, wire: tag & 7}
		b = rest
		switch f.wire {
		case 0:
			if f.v, b, ok = pbVarint(b); !ok {
				return nil, errPB
			}
		case 1, 5:
			n := 8
			if f.wire == 5 {
				n = 4
			}
			if len(b) < n {
				return nil, errPB
			}
			b = b[n:]
		case 2:
			var n uint64
			if n, b, ok = pbVarint(b); !ok || n > uint64(len(b)) {
				return nil, errPB
			}
			f.bytes, b = b[:n], b[n:]
		default:
			return nil, errPB
		}
		out = append(out, f)
	}
	return out, nil
}

// pbUint is the last varint with that number (proto3 "last one wins").
func pbUint(fs []pbField, num uint64) uint64 {
	for i := len(fs) - 1; i >= 0; i-- {
		if fs[i].num == num && fs[i].wire == 0 {
			return fs[i].v
		}
	}
	return 0
}

func pbBytes(fs []pbField, num uint64) []byte {
	for _, f := range fs {
		if f.num == num && f.wire == 2 {
			return f.bytes
		}
	}
	return nil
}

func pbAll(fs []pbField, num uint64) [][]byte {
	var out [][]byte
	for _, f := range fs {
		if f.num == num && f.wire == 2 {
			out = append(out, f.bytes)
		}
	}
	return out
}

func pbText(fs []pbField, num uint64) string {
	for i := len(fs) - 1; i >= 0; i-- {
		if fs[i].num == num && fs[i].wire == 2 {
			return strings.TrimSpace(string(fs[i].bytes))
		}
	}
	return ""
}

// pbTime decodes a google.protobuf.Timestamp.
func pbTime(b []byte) time.Time {
	fs, err := pbDecode(b)
	if err != nil {
		return time.Time{}
	}
	sec := pbUint(fs, 1)
	if sec == 0 || sec > 1<<40 {
		return time.Time{}
	}
	return time.Unix(int64(sec), int64(min(pbUint(fs, 2), 999_999_999)))
}

// ------------------------------------------------------------ messages

type agUsage struct {
	model                                    uint64
	in, out, cw, cr, thinking, visible       int64
	messageID, responseID, providerMessageID string
}

func (u agUsage) tokens() bool {
	return u.in+u.out+u.cw+u.cr+u.thinking+u.visible > 0
}

func (u agUsage) ids() []string {
	var out []string
	if u.responseID != "" {
		out = append(out, "response:"+u.responseID)
	}
	if u.providerMessageID != "" {
		out = append(out, "provider:"+u.providerMessageID)
	}
	if u.messageID != "" {
		out = append(out, "message:"+u.messageID)
	}
	return out
}

func agParseUsage(b []byte) (agUsage, error) {
	fs, err := pbDecode(b)
	if err != nil {
		return agUsage{}, err
	}
	n := func(i uint64) int64 { return int64(min(pbUint(fs, i), 1<<53)) }
	return agUsage{
		model: pbUint(fs, 1),
		in:    n(2), out: n(3), cw: n(4), cr: n(5), thinking: n(9), visible: n(10),
		messageID: pbText(fs, 7), responseID: pbText(fs, 11), providerMessageID: pbText(fs, 12),
	}, nil
}

// agUsages returns the primary usage and the retries, minus the one retry
// that mirrors the primary attempt.
func agUsages(primary []byte, retries [][]byte) ([]agUsage, error) {
	var out []agUsage
	var p *agUsage
	if primary != nil {
		u, err := agParseUsage(primary)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
		p = &out[0]
	}
	dropped := false
	for _, r := range retries {
		fs, err := pbDecode(r)
		if err != nil {
			return nil, err
		}
		b := pbBytes(fs, 2)
		if b == nil {
			continue
		}
		u, err := agParseUsage(b)
		if err != nil {
			return nil, err
		}
		if p != nil && !dropped && agMirror(u, *p) {
			dropped = true
			continue
		}
		out = append(out, u)
	}
	return out, nil
}

func agMirror(r, p agUsage) bool {
	if r.model != p.model || r.in != p.in || r.out != p.out || r.cw != p.cw || r.cr != p.cr || r.thinking != p.thinking || r.visible != p.visible {
		return false
	}
	pids := p.ids()
	for _, id := range r.ids() {
		found := false
		for _, q := range pids {
			found = found || q == id
		}
		if !found {
			return false
		}
	}
	return true
}

type agRow struct {
	idx     int64
	model   string
	modelID uint64
	usages  []agUsage
	primary bool // usages[0] is the row's own usage, not a retry
	t       time.Time
	steps   []int64 // generation rows: the steps they belong to
}

func agParseGeneration(b []byte) (agRow, error) {
	root, err := pbDecode(b)
	if err != nil {
		return agRow{}, err
	}
	chat, err := pbDecode(pbBytes(root, 1))
	if err != nil {
		return agRow{}, err
	}
	var r agRow
	if r.usages, err = agUsages(pbBytes(chat, 4), pbAll(chat, 17)); err != nil {
		return agRow{}, err
	}
	r.primary = pbBytes(chat, 4) != nil
	if start := pbBytes(chat, 9); start != nil {
		if fs, err := pbDecode(start); err == nil {
			r.t = pbTime(pbBytes(fs, 4))
		}
	}
	if r.model = pbText(chat, 19); r.model == "" {
		r.model = pbText(chat, 21)
	}
	r.modelID = pbUint(chat, 3)
	for _, f := range root {
		if f.num != 2 {
			continue
		}
		if f.wire == 0 {
			r.steps = append(r.steps, int64(f.v))
			continue
		}
		for p := f.bytes; len(p) > 0; {
			v, rest, ok := pbVarint(p)
			if !ok {
				break
			}
			r.steps, p = append(r.steps, int64(v)), rest
		}
	}
	return r, nil
}

func agParseStep(b []byte) (agRow, error) {
	fs, err := pbDecode(b)
	if err != nil {
		return agRow{}, err
	}
	var r agRow
	if r.usages, err = agUsages(pbBytes(fs, 9), pbAll(fs, 28)); err != nil {
		return agRow{}, err
	}
	r.primary = pbBytes(fs, 9) != nil
	if info := pbBytes(fs, 24); info != nil {
		mi, err := pbDecode(info)
		if err != nil {
			return agRow{}, err
		}
		if r.model = pbText(mi, 12); r.model == "" {
			r.model = pbText(mi, 8)
		}
		r.modelID = pbUint(mi, 1)
	}
	ts := pbBytes(fs, 8)
	if ts == nil {
		ts = pbBytes(fs, 1)
	}
	r.t = pbTime(ts)
	return r, nil
}

// --------------------------------------------------------------- database

func agBlobs(db, query string) ([]int64, [][]byte, error) {
	rows, err := sqliteJSON(db, query)
	if err != nil {
		return nil, nil, err
	}
	var idx []int64
	var blobs [][]byte
	for _, r := range rows {
		var i int64
		var h string
		_ = json.Unmarshal(r["idx"], &i)
		_ = json.Unmarshal(r["d"], &h)
		b, err := hex.DecodeString(h)
		if err != nil {
			return nil, nil, err
		}
		idx, blobs = append(idx, i), append(blobs, b)
	}
	return idx, blobs, nil
}

func agDatabase(db string) ([]agEvent, error) {
	if st, err := os.Stat(db); err != nil || st.Size() == 0 {
		return nil, nil
	}
	rows, err := sqliteJSON(db, "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil, err
	}
	tables := map[string]bool{}
	for _, r := range rows {
		var n string
		_ = json.Unmarshal(r["name"], &n)
		tables[n] = true
	}
	if !tables["gen_metadata"] {
		return nil, nil // e.g. conversation_summaries.db
	}
	bad := func(what string) error { return errors.New(db + ": " + what + " did not decode") }
	session := strings.TrimSuffix(filepath.Base(db), ".db")

	var fallback time.Time
	if tables["trajectory_metadata_blob"] {
		_, blobs, err := agBlobs(db, "SELECT 0 AS idx, hex(data) AS d FROM trajectory_metadata_blob ORDER BY rowid")
		if err != nil {
			return nil, err
		}
		for _, b := range blobs {
			fs, err := pbDecode(b)
			if err != nil {
				return nil, bad("trajectory metadata")
			}
			if t := pbTime(pbBytes(fs, 2)); !t.IsZero() {
				fallback = t
				break
			}
		}
	}

	gidx, gblobs, err := agBlobs(db, "SELECT idx, hex(data) AS d FROM gen_metadata ORDER BY idx")
	if err != nil {
		return nil, err
	}
	gens := make([]agRow, len(gblobs))
	for i, b := range gblobs {
		if gens[i], err = agParseGeneration(b); err != nil {
			return nil, bad("generation metadata")
		}
		gens[i].idx = gidx[i]
	}
	var steps []agRow
	if tables["steps"] {
		sidx, sblobs, err := agBlobs(db, "SELECT idx, hex(metadata) AS d FROM steps WHERE metadata IS NOT NULL ORDER BY idx")
		if err != nil {
			return nil, err
		}
		for i, b := range sblobs {
			r, err := agParseStep(b)
			if err != nil {
				return nil, bad("step metadata")
			}
			r.idx = sidx[i]
			steps = append(steps, r)
		}
	}

	stepID := func(i int64) string { return "step:" + session + ":" + strconv.FormatInt(i, 10) }
	genIDs := func(r agRow) []string {
		if len(r.steps) == 0 {
			return []string{"gen:" + session + ":" + strconv.FormatInt(r.idx, 10)}
		}
		var out []string
		for _, s := range r.steps {
			out = append(out, stepID(s))
		}
		return out
	}

	// Undated usage takes the time of a dated record it shares an identity with.
	known := map[string]time.Time{}
	note := func(t time.Time, ids []string, us []agUsage) {
		if t.IsZero() {
			return
		}
		for _, u := range us {
			ids = append(ids, u.ids()...)
		}
		for _, id := range ids {
			if old, ok := known[id]; !ok || t.Before(old) {
				known[id] = t
			}
		}
	}
	for _, s := range steps {
		note(s.t, []string{stepID(s.idx)}, s.usages)
	}
	for _, g := range gens {
		note(g.t, genIDs(g), g.usages)
	}

	var genModel string
	for i := len(gens) - 1; i >= 0 && genModel == ""; i-- {
		genModel = agRowModel(gens[i].model, gens[i].modelID)
	}

	var out []agEvent
	add := func(u agUsage, rowModel string, rowModelID uint64, t time.Time, fallbackIDs []string) {
		if !u.tokens() {
			return
		}
		ids := u.ids()
		if len(ids) == 0 {
			ids = fallbackIDs
		}
		direct := !t.IsZero()
		if !direct {
			for _, id := range append(append([]string{}, ids...), fallbackIDs...) {
				if k, ok := known[id]; ok {
					t, direct = k, true
					break
				}
			}
		}
		if t.IsZero() {
			t = fallback
		}
		if t.IsZero() {
			return
		}
		total := max(u.out, u.visible+u.thinking)
		visible := max(u.visible, total-u.thinking)
		// Provider is "google" whichever API served the call: the plan is Google's.
		out = append(out, agEvent{ids: ids, direct: direct, u: Usage{
			Model: agPickModel(u.model, rowModel, rowModelID), Provider: "google", Time: t,
			Input: nonNeg(u.in), Output: nonNeg(total), Reasoning: nonNeg(total - visible),
			CacheRead: nonNeg(u.cr), CacheWrite5m: nonNeg(u.cw), Session: session,
		}})
	}
	for _, s := range steps {
		model := agRowModel(s.model, s.modelID)
		if model == "" {
			model = genModel
		}
		for j, u := range s.usages {
			var fb []string
			if j == 0 && s.primary {
				fb = []string{stepID(s.idx)}
			}
			add(u, model, s.modelID, s.t, fb)
		}
	}
	current := ""
	for _, g := range gens {
		m := agRowModel(g.model, g.modelID)
		if m == "" && len(g.usages) > 0 && g.usages[0].model != 0 {
			m = agModelFromID(g.usages[0].model)
		}
		if m != "" {
			current = m
		}
		for j, u := range g.usages {
			var fb []string
			if j == 0 && g.primary {
				fb = genIDs(g)
			}
			add(u, current, g.modelID, g.t, fb)
		}
	}
	return out, nil
}

// agMerge folds records that share an identity into one, keeping the largest
// count of each kind, the best-known model and the earliest own timestamp.
func agMerge(events []agEvent) []agEvent {
	var slots []*agEvent
	owner := map[string]int{}
	for i := range events {
		e := events[i]
		var hits []int
		for _, id := range e.ids {
			if j, ok := owner[id]; ok && slots[j] != nil {
				dup := false
				for _, h := range hits {
					dup = dup || h == j
				}
				if !dup {
					hits = append(hits, j)
				}
			}
		}
		if len(hits) == 0 {
			slots = append(slots, &e)
			for _, id := range e.ids {
				owner[id] = len(slots) - 1
			}
			continue
		}
		target := hits[0]
		for _, h := range hits {
			target = min(target, h)
		}
		t := slots[target]
		for _, h := range hits {
			if h != target {
				agFold(t, slots[h])
				slots[h] = nil
			}
		}
		agFold(t, &e)
		for _, id := range t.ids {
			owner[id] = target
		}
	}
	var out []agEvent
	for _, s := range slots {
		if s != nil {
			out = append(out, *s)
		}
	}
	return out
}

func agFold(t, d *agEvent) {
	t.u.Input = max(t.u.Input, d.u.Input)
	t.u.Output = max(t.u.Output, d.u.Output)
	t.u.Reasoning = max(t.u.Reasoning, d.u.Reasoning)
	t.u.CacheRead = max(t.u.CacheRead, d.u.CacheRead)
	t.u.CacheWrite5m = max(t.u.CacheWrite5m, d.u.CacheWrite5m)
	if agModelRank(d.u.Model) > agModelRank(t.u.Model) {
		t.u.Model = d.u.Model
	}
	if (d.direct && !t.direct) || (d.direct == t.direct && d.u.Time.Before(t.u.Time)) {
		t.u.Time, t.direct = d.u.Time, d.direct
	}
	for _, id := range d.ids {
		found := false
		for _, x := range t.ids {
			found = found || x == id
		}
		if !found {
			t.ids = append(t.ids, id)
		}
	}
}

// ------------------------------------------------------------------ models

const agDefaultModel = "gemini-internal-model"

// agModelIDs maps the language server's Model enum to model ids.
var agModelIDs = map[uint64]string{
	246: "gemini-2.5-pro", 312: "gemini-2.5-flash", 313: "gemini-2.5-flash-thinking",
	329: "gemini-2.5-flash-thinking", 330: "gemini-2.5-flash-lite",
	281: "claude-sonnet-4", 282: "claude-sonnet-4", 290: "claude-opus-4", 291: "claude-opus-4",
	333: "claude-sonnet-4-5", 334: "claude-sonnet-4-5", 340: "claude-haiku-4-5", 341: "claude-haiku-4-5",
	342: "gpt-oss-120b-medium",
}

func agModelFromID(id uint64) string {
	if m, ok := agModelIDs[id]; ok {
		return m
	}
	if id >= 1000 {
		return agNormalize("model_placeholder_m" + strconv.FormatUint(id-1000, 10))
	}
	return "antigravity-model-" + strconv.FormatUint(id, 10)
}

func agRowModel(name string, id uint64) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	if id != 0 {
		return agModelFromID(id)
	}
	return ""
}

func agModelRank(m string) int {
	switch {
	case m == agDefaultModel || m == "":
		return 0
	case strings.HasPrefix(m, "model_placeholder_m") || strings.HasPrefix(m, "antigravity-model-"):
		return 1
	}
	return 2
}

// agPickModel prefers the usage record's own model enum, then the row's model
// when it names the same enum, then whatever is known.
func agPickModel(usageModel uint64, rowModel string, rowModelID uint64) string {
	var fromID string
	if usageModel != 0 {
		fromID = agModelFromID(usageModel)
	}
	row := agNormalize(rowModel)
	switch {
	case agModelRank(fromID) == 2:
		return fromID
	case agModelRank(row) == 2 && rowModelID == usageModel:
		return row
	case fromID != "":
		return fromID
	case row != "":
		return row
	}
	return agDefaultModel
}

var agNames = map[string]string{
	"gemini 3.8 flash": "gemini-3.8-flash", "gemini 3.8 flash thinking": "gemini-3.8-flash",
	"gemini 3.7 flash": "gemini-3.7-flash", "gemini 3.7 flash thinking": "gemini-3.7-flash",
	"gemini 3.7 pro": "gemini-3.7-pro", "gemini 3.7 pro thinking": "gemini-3.7-pro",
	"gemini 3.6 flash": "gemini-3.6-flash", "gemini 3 flash": "gemini-3.6-flash",
	"gemini 3.6 pro": "gemini-3.6-pro",
	"gemini 3 pro":   "gemini-3-pro", "gemini 3 pro thinking": "gemini-3-pro",
	"gemini 2.5 flash": "gemini-2.5-flash", "gemini 2.5 pro": "gemini-2.5-pro",
	"gemini 2.0 flash": "gemini-2.0-flash", "gemini 2 flash": "gemini-2.0-flash",
	"gemini 2.0 pro": "gemini-2.0-pro", "gemini 1.5 flash": "gemini-1.5-flash", "gemini 1.5 pro": "gemini-1.5-pro",
	"model_placeholder_m318": "gemini-3.8-flash-high", "model_placeholder_m319": "gemini-3.8-flash-medium",
	"model_placeholder_m320": "gemini-3.8-flash-low", "model_placeholder_m298": "gemini-3.7-flash-high",
	"model_placeholder_m299": "gemini-3.7-flash-medium", "model_placeholder_m300": "gemini-3.7-flash-low",
	"model_placeholder_m71": "gemini-3.6-flash-high", "model_placeholder_m72": "gemini-3.6-flash-medium",
	"model_placeholder_m73":  "gemini-3.6-flash-low",
	"model_placeholder_m417": "gemini-4-argon", "model_placeholder_m418": "gemini-4-argon", "model_placeholder_m419": "gemini-4-argon",
	"model_placeholder_m402": "claude-opus-5-5", "model_placeholder_m50": "gemini-3.1-flash-lite",
	"model_placeholder_m26": "claude-opus-4-6", "model_placeholder_m35": "claude-sonnet-4-6",
	"model_placeholder_m36": "gemini-3.1-pro", "model_placeholder_m37": "gemini-3.1-pro", "model_placeholder_m16": "gemini-3.1-pro",
	"model_placeholder_m18": "gemini-3-flash-preview", "model_placeholder_m84": "gemini-3-flash-preview", "model_placeholder_m47": "gemini-3-flash-preview",
	"model_placeholder_m132": "gemini-3.5-flash-high", "model_placeholder_m133": "gemini-3.5-flash-high",
	"model_placeholder_m187": "gemini-3.5-flash-extra-low", "model_placeholder_m20": "gemini-3.5-flash-medium",
	"model_openai_gpt_oss_120b_medium": "gpt-oss-120b-medium",
	"gemini-pro-default":               "gemini-3.1-pro", "gemini-pro-agent": "gemini-3.1-pro",
	"gemini-3-flash-agent": "gemini-3.5-flash-high", "gemini-3-flash-agent-a": "gemini-3.5-flash-high",
	"gemini-3-flash-agent-b": "gemini-3.5-flash-high", "gemini-3-flash-a": "gemini-3.5-flash-high",
	"gemini-3-flash-b": "gemini-3.5-flash-high", "gemini-3-flash-c": "gemini-3-flash-preview",
	"gemini-3-flash": "gemini-3-flash-preview", "gemini-3.5-flash-low": "gemini-3.5-flash-medium",
	"gemini-3.1-pro-high": "gemini-3.1-pro", "gemini-3.1-pro-low": "gemini-3.1-pro",
	"gemini-3-pro-high": "gemini-3-pro", "gemini-3-pro-low": "gemini-3-pro",
	"claude 3.7 sonnet": "claude-3-7-sonnet", "claude 3.7 sonnet thinking": "claude-3-7-sonnet",
	"claude 3.5 sonnet": "claude-3-5-sonnet", "claude 3.5 haiku": "claude-3-5-haiku", "claude 3 opus": "claude-3-opus",
}

// agNormalize turns Antigravity display names ("Gemini 3.8 Flash (High)") and
// internal aliases into model ids; effort variants stay visible.
func agNormalize(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if base, rest, ok := strings.Cut(lower, " ("); ok && !strings.Contains(base, "-") {
		if effort, ok := strings.CutSuffix(rest, ")"); ok {
			v := strings.ReplaceAll(base, " ", "-") + "-" + effort
			for _, fam := range []string{"gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash"} {
				for _, e := range []string{"high", "medium", "low"} {
					if v == fam+"-"+e {
						return v
					}
				}
			}
		}
	}
	base := lower
	if i := strings.Index(base, "("); i >= 0 {
		base = strings.TrimSpace(base[:i])
	}
	if m, ok := agNames[base]; ok {
		return m
	}
	c := strings.ReplaceAll(base, " ", "-")
	if strings.HasPrefix(c, "gemini-") || strings.HasPrefix(c, "claude-") || strings.HasPrefix(c, "gpt-") {
		return c
	}
	return s
}
