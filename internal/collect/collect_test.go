package collect

import (
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func opts(home string) Options {
	return Options{Home: home, Since: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Until: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
}

func sum(us []Usage) (in, out, cr, cw int64) {
	for _, u := range us {
		in += u.Input
		out += u.Output
		cr += u.CacheRead
		cw += u.CacheWrite5m + u.CacheWrite1h
	}
	return
}

func TestClaudeDedupAcrossFilesKeepsLargestOutput(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	line := func(out int, ts string) string {
		return `{"type":"assistant","timestamp":"` + ts + `","requestId":"req_1","sessionId":"s1","message":{"id":"msg_1","model":"claude-opus-5-5","usage":{"input_tokens":10,"cache_creation_input_tokens":100,"cache_read_input_tokens":1000,"output_tokens":` + itoa(out) + `,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":100},"speed":"fast"}}}` + "\n"
	}
	write(t, filepath.Join(home, ".claude/projects/p/a.jsonl"),
		line(5, "2026-11-10T00:00:00Z")+line(50, "2026-11-10T00:00:01Z")+
			`{"type":"assistant","timestamp":"2026-11-10T00:00:02Z","message":{"id":"x","model":"<synthetic>","usage":{"input_tokens":9,"output_tokens":9}}}`+"\n"+
			`{"type":"user","timestamp":"2026-11-10T00:00:03Z","message":{"content":"usage"}}`+"\n")
	// Resumed session copies the same response into another file.
	write(t, filepath.Join(home, ".claude/projects/p/b/subagents/c.jsonl"), line(50, "2026-11-10T00:00:01Z"))
	// Outside the window.
	write(t, filepath.Join(home, ".claude/projects/p/d.jsonl"), strings.ReplaceAll(line(7, "2026-10-01T00:00:00Z"), "req_1", "req_2"))

	us, err := claudeCode{}.Collect(opts(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 1 {
		t.Fatalf("got %d records, want 1: %+v", len(us), us)
	}
	u := us[0]
	if u.Output != 50 || u.Input != 10 || u.CacheRead != 1000 || u.CacheWrite1h != 100 || u.CacheWrite5m != 0 || !u.Fast {
		t.Fatalf("unexpected record %+v", u)
	}
}

func TestCodexDeltasAndDuplicates(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", "")
	tc := func(ts string, total, last [4]int) string {
		f := func(v [4]int) string {
			return `{"input_tokens":` + itoa(v[0]) + `,"cached_input_tokens":` + itoa(v[1]) + `,"output_tokens":` + itoa(v[2]) + `,"reasoning_output_tokens":` + itoa(v[3]) + `,"total_tokens":` + itoa(v[0]+v[2]) + `}`
		}
		return `{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":` + f(total) + `,"last_token_usage":` + f(last) + `},"rate_limits":{"plan_type":"plus"}}}` + "\n"
	}
	body := `{"timestamp":"2026-11-02T00:00:00Z","type":"session_meta","payload":{"id":"sess"}}` + "\n" +
		`{"timestamp":"2026-11-02T00:00:00Z","type":"turn_context","payload":{"model":"gpt-5.4"}}` + "\n" +
		`{"timestamp":"2026-11-02T00:00:01Z","type":"event_msg","payload":{"type":"token_count","info":null}}` + "\n" +
		tc("2026-11-02T00:00:02Z", [4]int{1000, 400, 100, 30}, [4]int{1000, 400, 100, 30}) +
		tc("2026-11-02T00:00:03Z", [4]int{1000, 400, 100, 30}, [4]int{1000, 400, 100, 30}) + // re-emitted
		tc("2026-11-02T00:00:04Z", [4]int{3000, 1400, 300, 30}, [4]int{2000, 1000, 200, 0})
	write(t, filepath.Join(home, ".codex/sessions/2026/11/02/rollout-x.jsonl"), body)

	CodexPlan = ""
	us, err := codex{}.Collect(opts(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 2 {
		t.Fatalf("got %d records, want 2", len(us))
	}
	in, out, cr, _ := sum(us)
	if in != 3000-1400 || cr != 1400 || out != 300 {
		t.Fatalf("in=%d cr=%d out=%d", in, cr, out)
	}
	if us[0].Model != "gpt-5.4" || CodexPlan != "plus" {
		t.Fatalf("model=%q plan=%q", us[0].Model, CodexPlan)
	}
}

func TestGeminiCachedInsideInput(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".gemini/tmp/h/chats/session-1.json"), `{"sessionId":"s","messages":[
	 {"id":"u1","type":"user","timestamp":"2026-11-03T00:00:00Z"},
	 {"id":"g1","type":"gemini","timestamp":"2026-11-03T00:00:01Z","model":"gemini-3-pro-preview",
	  "tokens":{"input":6261,"output":18,"cached":3017,"thoughts":353,"tool":0,"total":6632}}]}`)
	write(t, filepath.Join(home, ".gemini/tmp/h/chats/session-2.jsonl"),
		`{"id":"g2","type":"gemini","timestamp":"2026-11-03T00:00:02Z","model":"gemini-3-flash-preview","tokens":{"input":100,"output":10,"cached":0,"thoughts":5,"tool":2,"total":117}}`+"\n"+
			`{"id":"g2","type":"gemini","timestamp":"2026-11-03T00:00:02Z","model":"gemini-3-flash-preview","tokens":{"input":100,"output":10,"cached":0,"thoughts":5,"tool":2,"total":117}}`+"\n")
	us, err := geminiCLI{name: "gemini-cli", display: "Gemini CLI", dir: ".gemini"}.Collect(opts(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 2 {
		t.Fatalf("got %d records", len(us))
	}
	in, out, cr, _ := sum(us)
	if in != (6261-3017)+(100+2) || cr != 3017 || out != (18+353)+(10+5) {
		t.Fatalf("in=%d out=%d cr=%d", in, out, cr)
	}
}

func TestCopilotShutdownAndReceipts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("COPILOT_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	shutdown := `{"type":"session.shutdown","timestamp":"2026-11-05T00:00:00Z","data":{"modelMetrics":{"claude-haiku-4.5":{"requests":{"count":3,"cost":1},"usage":{"inputTokens":1000,"outputTokens":50,"cacheReadTokens":800,"cacheWriteTokens":100}}}}}` + "\n"
	// Two process runs of one session: summed.
	write(t, filepath.Join(home, ".copilot/session-state/a/events.jsonl"), shutdown+strings.Replace(shutdown, "11-05", "11-06", 1))
	// A session with receipts: shutdown totals are ignored, receipts dedup by accounting id.
	receipt := `{"type":"session.usage_record","id":"e1","timestamp":"2026-11-07T00:00:00Z","data":{"usage":{"model":"gpt-6.2-sol","inputTokens":500,"outputTokens":20,"cacheReadTokens":300,"cacheWriteTokens":0},"accounting":{"sourceSessionId":"b","sequence":1}}}` + "\n"
	write(t, filepath.Join(home, ".copilot/session-state/b/events.jsonl"), receipt+strings.Replace(shutdown, "11-05", "11-07", 1))
	write(t, filepath.Join(home, ".copilot/session-state/c/events.jsonl"), receipt)

	us, err := copilotCLI{}.Collect(opts(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 3 {
		t.Fatalf("got %d records: %+v", len(us), us)
	}
	in, out, cr, cw := sum(us)
	if in != 2*(1000-800-100)+(500-300) || out != 2*50+20 || cr != 2*800+300 || cw != 200 {
		t.Fatalf("in=%d out=%d cr=%d cw=%d", in, out, cr, cw)
	}
}

func TestClineAndRooCacheSemantics(t *testing.T) {
	home := t.TempDir()
	req := `[{"ts":1793836800000,"type":"say","say":"api_req_started","modelInfo":{"modelId":"anthropic/claude-sonnet-4.5","providerId":"openrouter"},"text":"{\"tokensIn\":1500,\"tokensOut\":40,\"cacheWrites\":200,\"cacheReads\":1000,\"cost\":0.01}"},
	 {"ts":1793836801000,"type":"say","say":"api_req_started","text":"{\"tokensIn\":0,\"tokensOut\":0}"}]`
	base := editorRoots(home)[0]
	write(t, filepath.Join(base, "saoudrizwan.claude-dev/tasks/1/ui_messages.json"), req)
	write(t, filepath.Join(base, "rooveterinaryinc.roo-cline/tasks/1/ui_messages.json"), req)

	c, _ := cline{name: "cline", ext: "saoudrizwan.claude-dev"}.Collect(opts(home))
	r, _ := cline{name: "roo-code", ext: "rooveterinaryinc.roo-cline"}.Collect(opts(home))
	if len(c) != 1 || len(r) != 1 {
		t.Fatalf("cline=%d roo=%d", len(c), len(r))
	}
	if c[0].Input != 1500 || r[0].Input != 300 || c[0].Model != "anthropic/claude-sonnet-4.5" {
		t.Fatalf("cline=%+v roo=%+v", c[0], r[0])
	}
}

func TestOpencodeLegacyJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OPENCODE_DATA_DIR", "")
	t.Setenv("XDG_DATA_HOME", "")
	write(t, filepath.Join(home, ".local/share/opencode/storage/message/ses/msg_1.json"),
		`{"id":"msg_1","sessionID":"ses","role":"assistant","modelID":"claude-sonnet-4-6","providerID":"anthropic","time":{"created":1793836800000},"tokens":{"input":10,"output":20,"reasoning":5,"cache":{"read":30,"write":40}}}`)
	write(t, filepath.Join(home, ".local/share/opencode/storage/message/ses/msg_2.json"),
		`{"id":"msg_2","sessionID":"ses","role":"assistant","modelID":"x","providerID":"claude-agent","time":{"created":1793836800000},"tokens":{"input":99,"output":99,"reasoning":0,"cache":{"read":0,"write":0}}}`)
	us, err := opencode{}.Collect(opts(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 1 || us[0].Output != 25 || us[0].CacheRead != 30 || us[0].CacheWrite5m != 40 {
		t.Fatalf("%+v", us)
	}
}

func TestQwenUsageMetadata(t *testing.T) {
	home := t.TempDir()
	t.Setenv("QWEN_DATA_DIR", "")
	write(t, filepath.Join(home, ".qwen/projects/p/chats/a.jsonl"),
		`{"uuid":"1","type":"assistant","timestamp":"2026-11-04T00:00:00Z","sessionId":"s","model":"qwen3-coder-plus","usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":200,"thoughtsTokenCount":50,"cachedContentTokenCount":400,"totalTokenCount":1250}}`+"\n")
	write(t, filepath.Join(home, ".qwen/projects/p/chats/archive/a.jsonl"),
		`{"uuid":"1","type":"assistant","timestamp":"2026-11-04T00:00:00Z","sessionId":"s","model":"qwen3-coder-plus","usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":200,"thoughtsTokenCount":50,"cachedContentTokenCount":400,"totalTokenCount":1250}}`+"\n")
	us, _ := qwenCode{}.Collect(opts(home))
	if len(us) != 1 || us[0].Input != 600 || us[0].CacheRead != 400 || us[0].Output != 250 {
		t.Fatalf("%+v", us)
	}
}

func TestGrokBuild(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GROK_HOME", "")
	write(t, filepath.Join(home, ".grok/sessions/%2Fx/s1/updates.jsonl"),
		`{"timestamp":1793836800,"params":{"sessionId":"s1","update":{"sessionUpdate":"turn_completed","usage":{"modelUsage":{"grok-4.5-build":{"inputTokens":1000,"outputTokens":100,"cachedReadTokens":600,"cacheCreationTokens":100,"reasoningTokens":40}}}}}}`+"\n")
	us, _ := grokBuild{}.Collect(opts(home))
	if len(us) != 1 || us[0].Input != 300 || us[0].CacheRead != 600 || us[0].Model != "grok-4.5" {
		t.Fatalf("%+v", us)
	}
}

func TestDroidSessionTotals(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DROID_SESSIONS_DIR", "")
	write(t, filepath.Join(home, ".factory/sessions/p/abc.settings.json"),
		`{"model":"claude-opus-5-5","providerLock":"anthropic","providerLockTimestamp":"2026-11-08T00:00:00Z","tokenUsage":{"inputTokens":10,"outputTokens":20,"cacheCreationTokens":30,"cacheReadTokens":40,"thinkingTokens":5,"totalTokens":105}}`)
	us, _ := factoryDroid{}.Collect(opts(home))
	if len(us) != 1 || us[0].Output != 25 {
		t.Fatalf("%+v", us)
	}
}

func TestKimiLegacyAndKimiCode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KIMI_DATA_DIR", "")
	status := `{"timestamp":1793836800.5,"message":{"type":"StatusUpdate","payload":{"message_id":"m1","token_usage":{"input_other":100,"output":20,"input_cache_read":300,"input_cache_creation":40,"total":460}}}}` + "\n"
	write(t, filepath.Join(home, ".kimi/config.json"), `{"model":"kimi-k2-thinking"}`)
	// The same StatusUpdate twice (re-emitted) and a zero one.
	write(t, filepath.Join(home, ".kimi/sessions/g/s1/wire.jsonl"), status+status+
		`{"timestamp":1793836801,"message":{"type":"StatusUpdate","payload":{"token_usage":{"input_other":0,"output":0}}}}`+"\n")
	// Too deep for either layout.
	write(t, filepath.Join(home, ".kimi/sessions/a/b/c/wire.jsonl"), status)
	turn := `{"type":"usage.record","model":"kimi-code/kimi-for-coding","usageScope":"turn","usage":{"inputOther":10,"output":5,"inputCacheRead":50,"inputCacheCreation":0},"time":1793836900000}` + "\n"
	write(t, filepath.Join(home, ".kimi-code/sessions/ws/s2/agents/main/wire.jsonl"), turn+
		`{"type":"usage.record","model":"kimi-code/kimi-for-coding","usageScope":"session","usage":{"inputOther":999,"output":999},"time":1793836901000}`+"\n")
	us, err := kimi{}.Collect(opts(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 2 {
		t.Fatalf("got %d records: %+v", len(us), us)
	}
	in, out, cr, cw := sum(us)
	if in != 110 || out != 25 || cr != 350 || cw != 40 {
		t.Fatalf("in=%d out=%d cr=%d cw=%d", in, out, cr, cw)
	}
	for _, u := range us {
		switch u.Session {
		case "s1":
			if u.Model != "kimi-k2-thinking" {
				t.Errorf("legacy model %q", u.Model)
			}
		case "s2":
			if u.Model != "kimi-for-coding" {
				t.Errorf("kimi code model %q", u.Model)
			}
		default:
			t.Errorf("session %q", u.Session)
		}
	}
}

func TestZcodeSQLite(t *testing.T) {
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 not installed")
	}
	home := t.TempDir()
	t.Setenv("ZCODE_HOME", "")
	db := filepath.Join(home, ".zcode/cli/db/db.sqlite")
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	sql := `CREATE TABLE session(id TEXT PRIMARY KEY, directory TEXT);
	  INSERT INTO session VALUES('s1','/work/project');
	  CREATE TABLE model_usage(id TEXT, session_id TEXT, started_at INTEGER, model_id TEXT, provider_id TEXT, status TEXT,
	    input_tokens INTEGER, output_tokens INTEGER, cache_creation_input_tokens INTEGER, cache_read_input_tokens INTEGER, computed_total_tokens INTEGER);
	  INSERT INTO model_usage VALUES('u1','s1',1793836800666,'GLM-5.3','builtin:zai-coding-plan','completed',100,10,15,25,110);
	  INSERT INTO model_usage VALUES('u2','s1',1793836801000,'glm-5.3','my-own-key','completed',100,10,15,25,110);
	  INSERT INTO model_usage VALUES('u3','s1',1793836802000,'GLM-5.3','builtin:zai-coding-plan','running',100,10,0,0,110);
	  INSERT INTO model_usage VALUES('u4','s1',1700000000000,'GLM-5.3','builtin:zai-coding-plan','completed',100,10,0,0,110);`
	if out, err := exec.Command(bin, db, sql).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	us, err := zcode{}.Collect(opts(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 2 {
		t.Fatalf("got %d records: %+v", len(us), us)
	}
	for _, u := range us {
		switch u.Provider {
		case "builtin:zai-coding-plan": // cache creation is billed as input on Z.ai
			if u.Input != 75 || u.CacheRead != 25 || u.CacheWrite5m != 0 || u.Output != 10 || u.Session != "s1" {
				t.Errorf("zai row %+v", u)
			}
		case "my-own-key":
			if u.Input != 60 || u.CacheRead != 25 || u.CacheWrite5m != 15 {
				t.Errorf("own-key row %+v", u)
			}
		default:
			t.Errorf("row %+v", u)
		}
	}
}

func TestZcodeOldSchema(t *testing.T) {
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 not installed")
	}
	home := t.TempDir()
	t.Setenv("ZCODE_HOME", filepath.Join(home, "z"))
	db := filepath.Join(home, "z/cli/db/db.sqlite")
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	sql := `CREATE TABLE model_usage(id TEXT, session_id TEXT, started_at INTEGER, model_id TEXT, status TEXT, input_tokens INTEGER, output_tokens INTEGER);
	  INSERT INTO model_usage VALUES('u1','s1',1793836800000,'glm-4.7','completed',100,10);`
	if out, err := exec.Command(bin, db, sql).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	us, err := zcode{}.Collect(opts(home))
	if err != nil || len(us) != 1 || us[0].Input != 100 || us[0].Output != 10 {
		t.Fatalf("%v %+v", err, us)
	}
}

// pb builds protobuf bytes: pairs of field number and value (uint64 = varint,
// string or []byte = length-delimited).
func pb(kv ...any) []byte {
	var b []byte
	uv := func(v uint64) {
		for v >= 0x80 {
			b = append(b, byte(v)|0x80)
			v >>= 7
		}
		b = append(b, byte(v))
	}
	for i := 0; i < len(kv); i += 2 {
		n := uint64(kv[i].(int))
		switch v := kv[i+1].(type) {
		case int:
			uv(n << 3)
			uv(uint64(v))
		case string:
			uv(n<<3 | 2)
			uv(uint64(len(v)))
			b = append(b, v...)
		case []byte:
			uv(n<<3 | 2)
			uv(uint64(len(v)))
			b = append(b, v...)
		}
	}
	return b
}

func TestAntigravityProtobuf(t *testing.T) {
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 not installed")
	}
	home := t.TempDir()
	t.Setenv("ANTIGRAVITY_DATA_DIR", "")
	const sec = 1793836800
	ts := func(s int) []byte { return pb(1, s, 2, 500_000_000) }
	usage := pb(2, 100, 3, 30, 5, 400, 9, 10, 10, 20, 11, "r1")
	gen0 := pb(
		1, pb(4, usage,
			9, pb(4, ts(sec)),
			17, pb(2, usage), // the mirror of the primary attempt
			17, pb(2, pb(2, 50, 3, 5, 7, "m2")),
			21, "Gemini 3.8 Flash (High)"),
		2, 1)
	gen1 := pb(1, pb(4, pb(2, 7, 3, 3))) // no ids, no time, no model
	step1 := pb(8, ts(sec+5), 9, usage)
	traj := pb(2, ts(sec+60))
	sql := `CREATE TABLE gen_metadata(idx INTEGER, data BLOB);
	  CREATE TABLE steps(idx INTEGER, step_type INTEGER, metadata BLOB);
	  CREATE TABLE trajectory_metadata_blob(data BLOB);
	  INSERT INTO gen_metadata VALUES(0, X'` + hex.EncodeToString(gen0) + `'), (1, X'` + hex.EncodeToString(gen1) + `');
	  INSERT INTO steps VALUES(1, 15, X'` + hex.EncodeToString(step1) + `'), (2, 14, NULL);
	  INSERT INTO trajectory_metadata_blob VALUES(X'` + hex.EncodeToString(traj) + `');`
	for _, dir := range []string{".gemini/antigravity/conversations", ".gemini/antigravity-backup/conversations"} {
		db := filepath.Join(home, dir, "c0ffee.db")
		if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(bin, db, sql).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	summaries := filepath.Join(home, ".gemini/antigravity/conversations/conversation_summaries.db")
	if out, err := exec.Command(bin, summaries, "CREATE TABLE s(a); INSERT INTO s VALUES(1);").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	us, err := antigravity{}.Collect(opts(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 3 {
		t.Fatalf("got %d records: %+v", len(us), us)
	}
	in, out, cr, cw := sum(us)
	if in != 100+50+7 || out != 30+5+3 || cr != 400 || cw != 0 {
		t.Fatalf("in=%d out=%d cr=%d cw=%d", in, out, cr, cw)
	}
	for _, u := range us {
		if u.Model != "gemini-3.8-flash-high" || u.Session != "c0ffee" {
			t.Errorf("model/session %+v", u)
		}
		switch u.Input {
		case 100:
			if u.Reasoning != 10 || !u.Time.Equal(time.Unix(sec, 500_000_000)) {
				t.Errorf("primary %+v", u)
			}
		case 7:
			if !u.Time.Equal(time.Unix(sec+60, 500_000_000)) {
				t.Errorf("undated usage should take the trajectory time: %v", u.Time)
			}
		}
	}
}

func TestAntigravityModelNames(t *testing.T) {
	for in, want := range map[string]string{
		"Gemini 3.8 Flash (High)": "gemini-3.8-flash-high",
		"Gemini 3 Pro (Thinking)": "gemini-3-pro",
		"gemini-3-flash-agent":    "gemini-3.5-flash-high",
		"MODEL_PLACEHOLDER_M26":   "claude-opus-4-6",
		"Claude Opus 5.5":         "claude-opus-5.5",
		"something-else":          "something-else",
	} {
		if got := agNormalize(in); got != want {
			t.Errorf("agNormalize(%q) = %q, want %q", in, got, want)
		}
	}
	if got := agModelFromID(333); got != "claude-sonnet-4-5" {
		t.Errorf("enum 333 = %q", got)
	}
	if got := agModelFromID(1000 + 318); got != "gemini-3.8-flash-high" {
		t.Errorf("placeholder enum = %q", got)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestGooseSQLite(t *testing.T) {
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 not installed")
	}
	home := t.TempDir()
	t.Setenv("GOOSE_PATH_ROOT", "")
	db := filepath.Join(home, ".local/share/goose/sessions/sessions.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	sql := `CREATE TABLE sessions(id TEXT, model_config_json TEXT, provider_name TEXT, created_at TEXT,
	  total_tokens INT, input_tokens INT, output_tokens INT, accumulated_total_tokens INT, accumulated_input_tokens INT, accumulated_output_tokens INT);
	  INSERT INTO sessions VALUES('s1','{"model_name":"gpt-5.4"}','openai','2026-11-09 10:00:00',0,10,5,0,1000,200);
	  INSERT INTO sessions VALUES('s2','{"model_name":"gpt-5.4"}','openai','2025-01-01 10:00:00',0,10,5,0,1000,200);`
	if out, err := exec.Command(bin, db, sql).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	us, err := goose{}.Collect(opts(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 1 || us[0].Input != 1000 || us[0].Output != 200 || us[0].Model != "gpt-5.4" {
		t.Fatalf("%+v", us)
	}
}

func TestSameRootReadOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude")+","+filepath.Join(home, ".claude/"))
	write(t, filepath.Join(home, ".claude/projects/p/a.jsonl"),
		`{"type":"assistant","timestamp":"2026-11-10T00:00:00Z","message":{"model":"claude-opus-5-5","usage":{"input_tokens":1,"output_tokens":1}}}`+"\n")
	if n := len(claudeCode{}.Paths(opts(home))); n != 1 {
		t.Fatalf("paths %d", n)
	}
	us, _ := claudeCode{}.Collect(opts(home))
	if len(us) != 1 {
		t.Fatalf("read %d times", len(us))
	}
}

func TestSQLitePathWithHash(t *testing.T) {
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 not installed")
	}
	db := filepath.Join(t.TempDir(), "App Support#1?x", "s.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, db, "CREATE TABLE t(a); INSERT INTO t VALUES(7);").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	rows, err := sqliteJSON(db, "SELECT a FROM t")
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
}

func TestCodexForkSkipsReplayedParent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", "")
	tc := func(ts string, total, last int) string {
		return `{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":` + itoa(total) + `,"output_tokens":1,"total_tokens":` + itoa(total+1) + `},"last_token_usage":{"input_tokens":` + itoa(last) + `,"output_tokens":1,"total_tokens":` + itoa(last+1) + `}}}}` + "\n"
	}
	parent := `{"timestamp":"2026-11-02T00:00:00Z","type":"session_meta","payload":{"id":"p","timestamp":"2026-11-02T00:00:00Z"}}` + "\n" + tc("2026-11-02T00:01:00Z", 100, 100)
	fork := `{"timestamp":"2026-11-03T00:00:00Z","type":"session_meta","payload":{"id":"f","forked_from_id":"p","timestamp":"2026-11-03T00:00:00Z"}}` + "\n" +
		tc("2026-11-02T00:01:00Z", 100, 100) + // replayed
		tc("2026-11-03T00:01:00Z", 150, 50)
	write(t, filepath.Join(home, ".codex/sessions/2026/11/02/rollout-p.jsonl"), parent)
	write(t, filepath.Join(home, ".codex/sessions/2026/11/03/rollout-f.jsonl"), fork)
	us, _ := codex{}.Collect(opts(home))
	in, _, _, _ := sum(us)
	if len(us) != 2 || in != 150 {
		t.Fatalf("records=%d input=%d, want 2 / 150", len(us), in)
	}
}
