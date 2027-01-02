<img src="assets/logo.png" alt="agentroi のロゴ: 死者の心臓を量るジャッカル頭の神アヌビスが、レポートの判定色の首飾りを着けている" width="140" align="right">

# agentroi

[English](README.md) | 日本語

[![CI](https://github.com/kanywst/agentroi/actions/workflows/ci.yml/badge.svg)](https://github.com/kanywst/agentroi/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/kanywst/agentroi)](https://github.com/kanywst/agentroi/releases)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

agentroi は、AI コーディングエージェントのサブスクに払っている額と、同じ使い方を API でした場合の額を比べるツールです。エージェントが手元に残しているログを読み、全トークンを従量課金の単価で計算します。

![架空のログで動かした agentroi: プラン未設定での 1 か月分の API 換算額、Claude Max 5x と Copilot Pro を設定した結果、日本語表示](demo/demo.gif)

デモのログは架空のものです。

## インストール

```sh
brew install --cask kanywst/tap/agentroi
```

Scoop (Windows):

```sh
scoop bucket add kanywst https://github.com/kanywst/scoop-bucket
scoop install kanywst/agentroi
```

Go から入れる場合:

```sh
go install github.com/kanywst/agentroi@latest
```

macOS、Linux、Windows のバイナリは [releases](https://github.com/kanywst/agentroi/releases) にあります。

opencode、Goose、ZCode、Antigravity のログを読むには `sqlite3` コマンドが必要です。macOS には最初から入っています。Linux ではディストリビューションの `sqlite3` パッケージを入れてください。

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

利用枠の記録、足りる一番安いプランの出し方、月ごとの推移は[マニュアル](docs/manual.ja.md)にあります。

## 数字の意味

倍率は、1 か月分の API 換算額を月額で割ったものです。5 倍なら、同じ使い方を API ですると月額の 5 倍かかるという意味です。仕事がどれだけ役に立ったかは分かりません。

読み方は課金方式で変わります。

- 上限付きのプラン (Claude、ChatGPT、Google AI など): 倍率がそのままお得度です。よく使う人なら数倍は普通です。
- API 単価のクレジット (2026-06-01 以降の GitHub Copilot): 1 倍前後になります。付属クレジットを超えた分は請求に上乗せされます。
- 自分の API キー (Cline、Roo Code、Kilo Code、Goose、Aider): 換算額が実際に払った額です。割る月額はありません。

[換算額の計算方法](docs/manual.ja.md#換算額の計算方法)はマニュアルにあります。

## 対応エージェント

Claude Code、Codex CLI、Gemini CLI、Antigravity、Qwen Code、Kimi Code、ZCode、GitHub Copilot CLI、opencode、Cline、Roo Code、Kilo Code、Grok Build CLI、Factory Droid、Goose、Aider。[それぞれで読むデータ](docs/manual.ja.md#対応エージェント)。

Cursor IDE、Windsurf、Devin、Amp、Kiro、Warp、Augment、Zed、Jules は、使用量が読める形で手元に残らないため数えません。

## プライバシー

- エージェントのファイルは読むだけです。書き込むのは自分の設定とユーザーキャッシュディレクトリだけです。
- 外部には何も送りません。テレメトリもありません。ネットワークに出るのは、`agentroi prices update` が GitHub から LiteLLM の公開価格表を取ってくるときだけです。
- レポートに出るのはトークン数、モデル名、金額です。プロンプト、コード、プロジェクト名は取り込みません。

## 制約

- セッションやターンの合計しか残さないエージェント (呼び出しごとの記録がない Copilot、Droid、Goose、Grok Build) は基本料金で計算します。合計からはどのリクエストが長コンテキスト料金に入ったか分からないので、下限値です。
- 価格表にないモデルは、エージェントがログに金額を残していればその額を使い、なければ $0 としてエージェントの下に警告を出します。
- プラン価格は `agentroi plans` に出る日付時点の各社料金ページから取っています。Google AI の USD 価格は、Google 自身のページが現地通貨しか出さなかったので第三者のページから取っています。
- 価格はどちらも日付つきで、古くなります。API 単価は `agentroi prices update` で更新できます。プラン価格は [`internal/plans/plans.json`](internal/plans/plans.json) に出典つきで置いてあります。訂正を歓迎します。

[その他の制約](docs/manual.ja.md#その他の制約)はマニュアルにあります。

## release の検証

各アーカイブには SBOM (`.sbom.json`) が付き、`checksums.txt` には release workflow が cosign の keyless 署名を付けています。

```sh
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/kanywst/agentroi/\.github/workflows/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt
```

## 開発

```sh
go test -race ./...
golangci-lint run
go run ./tools/genprices    # 埋め込みの価格スナップショットを LiteLLM から更新
vhs demo/demo.tape          # 架空のログからデモを撮り直す
```

`vX.Y.Z` タグを push すると GoReleaser が release を公開し、Homebrew の cask を更新します。

## ライセンス

[MIT](LICENSE)
