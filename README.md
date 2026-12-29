# agentroi

<img src="assets/logo.png" alt="agentroi logo: Anubis, the jackal-headed weigher of hearts, wearing a collar in the report's verdict colors" width="140" align="right">

English | [日本語](README.ja.md)

[![CI](https://github.com/kanywst/agentroi/actions/workflows/ci.yml/badge.svg)](https://github.com/kanywst/agentroi/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/kanywst/agentroi)](https://github.com/kanywst/agentroi/releases)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

agentroi compares what you pay for AI coding-agent subscriptions with what the same usage would cost on the API. It reads the logs your agents already keep on disk and prices every token at the pay-as-you-go rate.

![agentroi on made-up logs: the API value of a month with no plan set, then with Claude Max 5x and Copilot Pro set, then the Japanese report](demo/demo.gif)

The logs in the demo are made up.

## Install

```sh
brew install --cask kanywst/tap/agentroi
```

Scoop, on Windows:

```sh
scoop bucket add kanywst https://github.com/kanywst/scoop-bucket
scoop install kanywst/agentroi
```

With Go:

```sh
go install github.com/kanywst/agentroi@latest
```

Binaries for macOS, Linux and Windows are on the [releases page](https://github.com/kanywst/agentroi/releases).

opencode, Goose, ZCode and Antigravity need the `sqlite3` command. macOS ships it. On Linux, install your distribution's `sqlite3` package.

## Use

```sh
agentroi                                   # the last 30 days
agentroi set claude=max-5x chatgpt=plus    # remember your plans
agentroi --plan claude=ultra               # what if, for this run only
agentroi --month last                      # the previous calendar month
agentroi --since 2026-11-01 --until 2026-12-01
agentroi --detail                          # every model, and the return on every other plan
agentroi --json                            # for scripts and dashboards
agentroi --lang ja                         # Japanese (the default follows $LANG)
agentroi history                           # the return month by month
agentroi agents                            # which agents were found, and where
agentroi plans                             # the plan catalog, with prices and sources
agentroi prices update                     # refresh API prices from LiteLLM
```

A plan is `SUBSCRIPTION=PLAN` (`claude=pro`, `copilot=pro+`) or `SUBSCRIPTION=USD` for anything the catalog does not have (`qwen=12`, or `claude=150` for a discounted seat). `set` writes them to `~/.config/agentroi/config.json`; `--plan` overrides it for one run. Without a plan, agentroi shows the API value and the return each plan would give.

Codex logs your ChatGPT plan, so it is picked up without `set`. ChatGPT Pro is logged as plain `pro` and taken to be the $100 tier; set `chatgpt=pro-200` or `pro-500` if you pay more.

The [manual](docs/manual.md) covers usage limits, the cheapest plan that fits, and the monthly history.

## What the number means

The return is the API value of a month divided by the monthly fee. A return of 5x means that the same usage would cost five times the fee on the API. It says nothing about how useful the work was.

How the plan bills matters:

- Plans with a quota, such as Claude, ChatGPT and Google AI: the return is the deal you are getting. Several times over is normal for heavy use.
- Credits at API rates, which is GitHub Copilot since 2026-06-01: about 1x is expected. Value past the included credits is extra on your bill.
- Your own API key, as with Cline, Roo Code, Kilo Code, Goose and Aider: the value is what you spent. There is no fee to divide by.

[How the value is calculated](docs/manual.md#how-the-value-is-calculated) is in the manual.

## Supported agents

Claude Code, Codex CLI, Gemini CLI, Antigravity, Qwen Code, Kimi Code, ZCode, GitHub Copilot CLI, opencode, Cline, Roo Code, Kilo Code, Grok Build CLI, Factory Droid, Goose and Aider. [What is read for each](docs/manual.md#supported-agents).

Cursor IDE, Windsurf, Devin, Amp, Kiro, Warp, Augment, Zed and Jules are not counted, because they do not leave their usage on disk in a readable form.

## Privacy

- agentroi only reads your agents' files. It writes to its own config and its user cache directory.
- Nothing leaves your machine, and there is no telemetry. The one network call is `agentroi prices update`, which downloads LiteLLM's public price table from GitHub.
- The report shows token counts, model names and dollar amounts. Prompts, code and project names are never read into it.

## Limits

- Agents that log session or turn totals (Copilot without receipts, Droid, Goose, Grok Build) are priced at base rates: a total cannot tell which requests crossed a long-context tier, so their value is a floor.
- A model the price table does not know is priced from the agent's own logged cost if it wrote one, and otherwise counts as $0 with a warning under the agent.
- Plan prices come from each vendor's pricing page on the date in `agentroi plans`. Google AI's USD prices come from third-party pages, because Google's own page showed only local currency.
- Both price lists are dated and go out of date. `agentroi prices update` refreshes the API prices. Plan prices are in [`internal/plans/plans.json`](internal/plans/plans.json) with a source for each, and corrections are welcome.

[More limits](docs/manual.md#more-limits) are in the manual.

## Verifying a release

Each archive has an SBOM (`.sbom.json`), and `checksums.txt` is signed by the release workflow with keyless cosign:

```sh
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/kanywst/agentroi/\.github/workflows/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt
```

## Development

```sh
go test -race ./...
golangci-lint run
go run ./tools/genprices    # refresh the embedded price snapshot from LiteLLM
vhs demo/demo.tape          # re-record the demo from made-up logs
```

Pushing a `vX.Y.Z` tag runs GoReleaser, which publishes the release and updates the Homebrew cask.

## License

[MIT](LICENSE)
