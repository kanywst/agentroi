# agentroi

<img src="assets/logo.png" alt="agentroi のロゴ: 死者の心臓を量るジャッカル頭の神アヌビスが、レポートの判定色の首飾りを着けている" width="140" align="right">

[English](README.md) | 日本語

[![CI](https://github.com/kanywst/agentroi/actions/workflows/ci.yml/badge.svg)](https://github.com/kanywst/agentroi/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/kanywst/agentroi.svg)](https://pkg.go.dev/github.com/kanywst/agentroi)
[![Release](https://img.shields.io/github/v/release/kanywst/agentroi)](https://github.com/kanywst/agentroi/releases)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

AI コーディングエージェントのサブスク、元は取れているか。agentroi はエージェントが手元に残しているログを読み、全トークンを従量課金の API 単価で計算し、毎月払っている額で割ります。

![架空のログで動かした agentroi: プラン未設定での 1 か月分の API 換算額、Claude Max 5x と Copilot Pro を設定した結果、日本語表示](demo/demo.gif)

デモのログは [`tools/demodata`](tools/demodata) で作った架空のものです。`vhs demo/demo.tape` で撮り直せます。

使用量トラッカーは、何トークン使って API ならいくらかかったかを教えてくれます。でも毎月の $100 や $200 が得なのか、4 つ契約しているサブスクのどれを解約すべきかは教えてくれません。agentroi は API 換算額と月額をサブスクごとに並べます。上限付きのプラン (倍率に意味がある) と、API 単価でクレジットを消費するプラン (1 倍前後が設計どおり) も区別します。

## インストール

```sh
brew install --cask kanywst/tap/agentroi
```

Go から入れる場合:

```sh
go install github.com/kanywst/agentroi@latest
```

[releases](https://github.com/kanywst/agentroi/releases) にもバイナリがあります (macOS、Linux、Windows。`checksums.txt` は cosign の keyless 署名付き)。

opencode、Goose、ZCode、Antigravity はデータを SQLite に置いていて、agentroi は `sqlite3` CLI 経由で読みます。macOS には最初から入っています。Linux ではディストリビューションの `sqlite3` パッケージを入れてください。

## 使い方

```sh
agentroi                                   # 直近 30 日
agentroi set claude=max-5x chatgpt=plus    # 契約中のプランを保存
agentroi --plan claude=ultra               # この実行だけ別プランで試算
agentroi --month last                      # 先月 (暦月)
agentroi --since 2026-11-01 --until 2026-12-01
agentroi --detail                          # 全モデルと、他プランにした場合の倍率
agentroi --json                            # スクリプトやダッシュボード向け
agentroi --lang en                         # 英語 (既定は $LANG に従う)
agentroi history                           # 月ごとの推移
agentroi agents                            # 見つかったエージェントと場所
agentroi plans                             # プラン一覧 (価格と出典つき)
agentroi prices update                     # API 単価を LiteLLM から更新
```

プランは `サブスク=プラン` (`claude=pro`、`copilot=pro+`) か、一覧にないものは `サブスク=USD` (`qwen=12`、割引で $150 なら `claude=150`) で指定します。`set` は `~/.config/agentroi/config.json` に書き込み、`--plan` はその実行だけ上書きします。プラン未設定なら、API 換算額と各プランにした場合の倍率を出します。

ChatGPT のプランは Codex のログに残るので、`set` しなくても拾います。ただし ChatGPT Pro はログ上ただの `pro` なので $100 のプランとみなします。もっと払っているなら `chatgpt=pro-200` か `pro-500` を設定してください。

### 利用枠と、足りるプラン

Codex は 5 時間枠と週の枠をどれだけ使ったかをセッションログに書くので、サブスクの行の下に最大値を出します。Claude Code は利用枠をステータスラインのコマンドにしか渡さないので、記録するには `~/.claude/settings.json` でステータスラインを agentroi に向けてください。

```json
{ "statusLine": { "type": "command", "command": "agentroi statusline" } }
```

直近の倍率と利用枠 (`roi 4.9x · 5h 23% · 7d 41%`) を表示し、変化をログに残します。期間内に週の枠の記録があれば、レポートは週の最大値を Claude の各プランに換算し (週の枠は Max が Pro の 5 倍、Ultra が 10 倍)、80% 未満に収まる一番安いプランを出します。

### 推移

Claude Code は既定で 30 日たったトランスクリプトを消します。`--agent` なしでレポートを出すたびに、まるごと期間に入った日の API 換算額を agentroi のキャッシュに残し、4 週間より古い日の値はログが減っても下げません。`agentroi history` で月ごとに並べて見られます。月額はいま設定しているプランで計算します。

## 数字の意味

- **API 換算額**: トークン数 × そのモデルの従量課金単価。単価は [LiteLLM の価格表](https://github.com/BerriAI/litellm/blob/main/model_prices_and_context_window.json) のスナップショットです。キャッシュ読み込み、5 分と 1 時間のキャッシュ書き込み、長コンテキスト料金 (価格表にあれば 100k、200k、272k トークン超)、Claude の fast mode、US 限定推論の 1.1 倍は別々に計算します。ローカルモデル (Ollama、LM Studio) は $0 です。
- **月あたり**: 期間内の換算額 × 30.44 ÷ 期間の日数。既定の 30 日なら今のペースです。
- **倍率**: 月あたりの API 換算額 ÷ 月額。大見出しの数字は、月額のある全サブスクの合計です。

測っているのは同じ使い方を API でしたらいくらかかるかで、どれだけ仕事が進んだかではありません。倍率が高いのは、あなたの使い方ではサブスクの方が API より安いという意味で、トークンが有効に使われたという意味ではありません。

倍率の読み方は課金方式で変わります:

| 課金方式 | サブスク | 倍率の読み方 |
| --- | --- | --- |
| 上限付き | Claude、ChatGPT (Codex)、Google AI (Gemini CLI、Antigravity)、Grok、Factory (Droid)、opencode Go、Qwen、Kimi (Kimi Code)、Z.ai GLM Coding Plan (ZCode) | お得度そのもの。ヘビーに使えば数倍は普通 |
| API 単価のクレジット | GitHub Copilot (2026-06-01 以降) | 1 倍前後が設計どおり。付属クレジットを超えた分はボーナスではなく請求に乗る超過分 |
| 自分の API キー | Cline、Roo Code、Kilo Code、Goose、Aider | 実際に払った額。割る月額はない |

opencode はルーターなので、使用量は請求先に振り分けます。opencode 自身のプロバイダ経由は opencode Go に、Copilot プロバイダ経由は Copilot に、それ以外は自分の API キーに入ります。ZCode も同じで、Z.ai 自身のプロバイダ経由は GLM Coding Plan に、自分のキーで設定したプロバイダ経由は自分の API キーに入ります。Cline で Claude Code プロバイダを通したリクエストは Claude Code 側に任せて、二重には数えません。

## 使用量トラッカーとの違い

| | [ccusage](https://github.com/ccusage/ccusage)、[tokscale](https://github.com/junhoyeo/tokscale)、[splitrail](https://github.com/Piebald-AI/splitrail) | agentroi |
| --- | --- | --- |
| 答える問い | 何トークン使って、API ならいくらか | 各サブスクが月額に見合っているか |
| プランと月額 | 扱わない | 出典つき・日付つきで 11 サブスクを収録。Codex のプランはログから検出 |
| 課金方式 | 区別しない | 上限付き、API 単価のクレジット、自分のキーを分けて出す |
| レポート | 日別、月別、セッション別、ライブダッシュボード、ランキング | 1 画面: サブスク別・エージェント別の倍率 |
| エージェント | 14 以上 | 16 (下の表) |

細かい内訳はトラッカーで見てください。agentroi は、トラッカーが答えない問いだけに答えます。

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

## プライバシー

- agentroi は読むだけです。エージェントのファイルは変更しません。書き込むのは自分の設定 (`set`) と、ユーザーキャッシュディレクトリにある価格スナップショット (`prices update`)、日ごと・サブスクごとの API 換算額 (`history.json`)、ステータスラインが受け取った Claude Code の利用枠 (`claude-quota.jsonl`) だけです。
- 外部には何も送りません。ネットワークに出るのは `agentroi prices update` が GitHub から LiteLLM の公開価格表を取ってくるときだけです。テレメトリはありません。
- レポートに出るのはトークン数、モデル名、金額です。プロンプト、コード、プロジェクト名は取り込みません。

## 制約

- セッションやターンの合計しか残さないエージェント (呼び出しごとの記録がない Copilot、Droid、Goose、Grok Build) は基本料金で計算します。合計からはどのリクエストが長コンテキスト料金に入ったか分からないので、下限値です。
- 価格表にないモデルは、エージェントがログに金額を残していればその額を使い、なければ $0 としてエージェントの下に警告を出します。
- fast mode の料金が公開されていないモデルの fast mode は通常料金で計算し、過小評価として注記します。
- 呼び出しごとの記録がない古い Copilot CLI のセッションは、終了時にしか使用量を書きません。開いたままのセッションや強制終了したセッションは、それまで数えられません。
- プラン価格は `agentroi plans` に出る日付時点の各社料金ページから取っています。Google AI の USD 価格は、Google 自身のページが現地通貨しか出さなかったので第三者のページから取っています。

## 価格とプランは古くなる

どちらも日付つきです。`agentroi prices update` で最新の LiteLLM スナップショットをユーザーキャッシュディレクトリに保存でき、`--prices FILE` で自分のトークン単価をフィールド単位で上書きできます。プラン価格は [`internal/plans/plans.json`](internal/plans/plans.json) にサブスクごとの出典 URL つきで置いてあります。新しい出典つきの pull request を歓迎します。

## 開発

```sh
go test -race ./...
golangci-lint run
go run ./tools/genprices    # 埋め込みの価格スナップショットを LiteLLM から更新
vhs demo/demo.tape          # 架空のログからデモを撮り直す
```

CI は push のたびに macOS と Linux でテストし、linter を回します。`vX.Y.Z` タグを push すると GoReleaser が macOS、Linux、Windows 向けにビルドし、チェックサムに cosign で署名し、SBOM を添付し、[kanywst/homebrew-tap](https://github.com/kanywst/homebrew-tap) の Homebrew cask を更新します。

## ライセンス

[MIT](LICENSE)
