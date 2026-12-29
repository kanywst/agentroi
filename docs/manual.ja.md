# agentroi マニュアル

[English](manual.md) | 日本語 | [README](../README.ja.md)

## 利用枠と、足りるプラン

Codex は 5 時間枠と週の枠をどれだけ使ったかをセッションログに書くので、サブスクの行の下に最大値を出します。Claude Code は利用枠をステータスラインのコマンドにしか渡さないので、記録するには `~/.claude/settings.json` でステータスラインを agentroi に向けてください。

```json
{ "statusLine": { "type": "command", "command": "agentroi statusline" } }
```

直近の倍率と利用枠 (`roi 4.9x · 5h 23% · 7d 41%`) を表示し、変化をログに残します。期間内に週の枠の記録があれば、レポートは週の最大値を Claude の各プランに換算し (週の枠は Max が Pro の 5 倍、Ultra が 10 倍)、80% 未満に収まる一番安いプランを出します。

## 推移

Claude Code は既定で 30 日たったトランスクリプトを消します。`--agent` なしでレポートを出すたびに、まるごと期間に入った日の API 換算額を agentroi のキャッシュに残し、4 週間より古い日の値はログが減っても下げません。`agentroi history` で月ごとに並べて見られます。月額はいま設定しているプランで計算します。

## 換算額の計算方法

- API 換算額は、トークン数 × そのモデルの従量課金単価です。単価は [LiteLLM の価格表](https://github.com/BerriAI/litellm/blob/main/model_prices_and_context_window.json) のスナップショットです。キャッシュ読み込み、5 分と 1 時間のキャッシュ書き込み、長コンテキスト料金 (価格表にあれば 100k、200k、272k トークン超)、Claude の fast mode、US 限定推論の 1.1 倍は別々に計算します。ローカルモデル (Ollama、LM Studio) は $0 です。
- 月あたりの額は、期間内の換算額 × 30.44 ÷ 期間の日数です。既定の 30 日なら今のペースです。
- 倍率は、月あたりの API 換算額 ÷ 月額です。大見出しの数字は、月額のある全サブスクの合計です。

`agentroi prices update` は最新の LiteLLM スナップショットをユーザーキャッシュディレクトリに保存します。`--prices FILE` を使うと、自分のトークン単価をフィールド単位で上書きできます。

## サブスクごとの課金方式

| 課金方式 | サブスク |
| --- | --- |
| 上限付き | Claude、ChatGPT (Codex)、Google AI (Gemini CLI、Antigravity)、Grok、Factory (Droid)、opencode Go、Qwen、Kimi (Kimi Code)、Z.ai GLM Coding Plan (ZCode) |
| API 単価のクレジット | GitHub Copilot (2026-06-01 以降) |
| 自分の API キー | Cline、Roo Code、Kilo Code、Goose、Aider |

opencode はルーターなので、使用量は請求先に振り分けます。opencode 自身のプロバイダ経由は opencode Go に、Copilot プロバイダ経由は Copilot に、それ以外は自分の API キーに入ります。ZCode も同じで、Z.ai 自身のプロバイダ経由は GLM Coding Plan に、自分のキーで設定したプロバイダ経由は自分の API キーに入ります。Cline で Claude Code プロバイダを通したリクエストは Claude Code 側に任せて、二重には数えません。

## 対応エージェント

| エージェント | 読むデータ | 備考 |
| --- | --- | --- |
| Claude Code | `~/.claude/projects/**/*.jsonl`、`~/.config/claude`、`$CLAUDE_CONFIG_DIR` | 再開セッションやサブエージェントをまたいで message id と request id で重複除去 |
| Codex CLI | `$CODEX_HOME/sessions`、`archived_sessions` | ターンごとの差分。繰り返された token count と fork に再生された履歴は除外 |
| Gemini CLI | `~/.gemini/tmp/*/chats/session-*.json(l)` | Gemini 3.6 / 3.8 Flash は 2027-01-01 より前を 2026 年の料金、以降を倍額の料金で計算 |
| Antigravity | `~/.gemini/antigravity*/conversations/*.db`、`~/.config/antigravity/conversations`、`$ANTIGRAVITY_DATA_DIR` | SQLite 内の protobuf。step、generation、retry に重ねて残る 1 回の呼び出しは 1 回だけ数える |
| Qwen Code | `~/.qwen/projects/*/chats/**/*.jsonl` | アーカイブ済みのチャットも 1 回だけ数える |
| Kimi Code | `~/.kimi/sessions/**/wire.jsonl`、`~/.kimi-code/sessions/**/wire.jsonl`、`$KIMI_DATA_DIR` | Kimi Code のセッション累計は除外。`kimi-for-coding` は 2026-04-20 より前を K2.5、以降を K2.6 で計算 |
| ZCode | `~/.zcode/cli/db/db.sqlite`、`$ZCODE_HOME` | 完了した呼び出しだけ。プロジェクトのパスを持つ session テーブルは読まない |
| GitHub Copilot CLI | `~/.copilot/session-state/*/events.jsonl` | 呼び出しごとの記録があればそれを、なければ実行ごとの合計を使う |
| opencode | `~/.local/share/opencode/opencode.db`、古い版は `storage/message` | |
| Cline、Roo Code、Kilo Code | VS Code、Cursor、Windsurf、VSCodium、Kiro の拡張ストレージ内の `tasks/*/ui_messages.json` | |
| Grok Build CLI (旧 Cursor) | `~/.grok/sessions/**/updates.jsonl` | |
| Factory Droid | `~/.factory/sessions/**/*.settings.json` | セッション合計。日付はセッション開始時 |
| Goose | `sessions.db` | セッション合計。キャッシュの内訳なし |
| Aider | `--analytics-log` のファイル (`$AIDER_ANALYTICS_LOG` か `~/.aider/analytics.jsonl`) | チャット履歴は千単位に丸められているので使わない |

使用量が読める形で手元に残らないため数えないもの: Cursor IDE、Windsurf と Devin Desktop、クラウドの Devin、Amp、Kiro、Warp、Augment、Zed、Jules。理由は `agentroi plans` に個別に出ます。

## agentroi が書き込むもの

- `~/.config/agentroi/config.json`: `set` で保存したプラン。
- ユーザーキャッシュディレクトリ: 価格スナップショット (`prices update`)、日ごと・サブスクごとの API 換算額 (`history.json`)、ステータスラインが受け取った Claude Code の利用枠 (`claude-quota.jsonl`)。

## その他の制約

- fast mode の料金が公開されていないモデルの fast mode は通常料金で計算し、過小評価として注記します。
- 呼び出しごとの記録がない古い Copilot CLI のセッションは、終了時にしか使用量を書きません。開いたままのセッションや強制終了したセッションは、それまで数えられません。
