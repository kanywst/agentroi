# agentroi

<img src="assets/logo.png" alt="agentroi logo: Anubis, the jackal-headed weigher of hearts, wearing a collar in the report's verdict colors" width="140" align="right">

English | [日本語](README.ja.md)

[![CI](https://github.com/kanywst/agentroi/actions/workflows/ci.yml/badge.svg)](https://github.com/kanywst/agentroi/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/kanywst/agentroi.svg)](https://pkg.go.dev/github.com/kanywst/agentroi)
[![Release](https://img.shields.io/github/v/release/kanywst/agentroi)](https://github.com/kanywst/agentroi/releases)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Are your AI coding-agent subscriptions paying off? agentroi reads the logs your agents already keep on disk, prices every token at the pay-as-you-go API rate, and divides by what you pay each month.

![agentroi on made-up logs: the API value of a month with no plan set, then with Claude Max 5x and Copilot Pro set, then the Japanese report](demo/demo.gif)

The logs in the demo are made up by [`tools/demodata`](tools/demodata). `vhs demo/demo.tape` re-records it.

Usage trackers tell you how many tokens you burned and what that would cost on the API. They do not tell you whether the $100 or $200 you pay each month is the better deal, or which of your four subscriptions is the one to cancel. agentroi puts the API value next to the fee, per subscription, and knows which plans bill by quota (where the multiple matters) and which bill credits at API rates (where about 1x is the design).

## Install

```sh
brew install --cask kanywst/tap/agentroi
```

Or with Go:

```sh
go install github.com/kanywst/agentroi@latest
```

Or take a binary from [releases](https://github.com/kanywst/agentroi/releases) (macOS, Linux and Windows; `checksums.txt` is signed with cosign, keyless).

opencode, Goose, ZCode and Antigravity keep their data in SQLite, which agentroi reads through the `sqlite3` CLI. macOS ships it; on Linux install your distribution's `sqlite3` package.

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

### Usage limits and the plan that fits

Codex writes how much of its 5-hour and weekly limits you have used into its session logs, and agentroi shows the peak under the subscription. Claude Code hands its limits only to the status line command, so to record them, point the status line at agentroi in `~/.claude/settings.json`:

```json
{ "statusLine": { "type": "command", "command": "agentroi statusline" } }
```

It prints the last return and the limits (`roi 4.9x · 5h 23% · 7d 41%`) and logs each change. Once a weekly reading is in the window, the report scales the weekly peak to every Claude plan (Max is 5x Pro's weekly limit, Ultra 10x) and names the cheapest one that stays under 80%.

### History

Claude Code deletes transcripts after 30 days by default. Every report without `--agent` keeps the API value of each whole day in agentroi's cache, and a day older than four weeks is never lowered when its logs thin out. `agentroi history` shows the months side by side, against the plans you have set today.

## What the number means

- **API value**: tokens × the provider's pay-as-you-go price for that model, from a snapshot of [LiteLLM's price table](https://github.com/BerriAI/litellm/blob/main/model_prices_and_context_window.json). Cache reads, 5-minute and 1-hour cache writes, long-context tiers (over 100k, 200k or 272k tokens, wherever the model's price sheet has one), Claude fast mode and the 1.1x US-only inference surcharge are priced separately. Local models (Ollama, LM Studio) count as $0.
- **Per month**: the window's value × 30.44 ÷ days in the window. With the default 30 days, that is your current pace.
- **Return**: API value per month ÷ fee per month. The headline adds up every subscription that has a fee.

It measures what the same usage would cost on the API, not how much work it got done. A high return means the subscription is cheaper than the API for the way you use it, not that the tokens were well spent.

How the plan bills changes what the return tells you:

| Billing | Subscriptions | Read the return as |
| --- | --- | --- |
| Quota | Claude, ChatGPT (Codex), Google AI (Gemini CLI, Antigravity), Grok, Factory (Droid), opencode Go, Qwen, Kimi (Kimi Code), Z.ai GLM Coding Plan (ZCode) | the deal you are getting; several times over is normal for heavy use |
| Credits at API rates | GitHub Copilot (since 2026-06-01) | about 1x by design; value past the included credits is overage on your bill, not a bonus |
| Your own API key | Cline, Roo Code, Kilo Code, Goose, Aider | your actual spend; there is no fee to divide by |

opencode is a router, so its usage goes where it was billed: to opencode Go through opencode's own providers, to Copilot through the Copilot provider, and to your own key otherwise. ZCode works the same way: Z.ai's own providers count toward the GLM Coding Plan, and a provider you set up with your own key counts as your own spend. Cline requests sent through the Claude Code provider are left to Claude Code, so nothing is counted twice.

## Next to a usage tracker

| | [ccusage](https://github.com/ccusage/ccusage), [tokscale](https://github.com/junhoyeo/tokscale), [splitrail](https://github.com/Piebald-AI/splitrail) | agentroi |
| --- | --- | --- |
| Answers | how many tokens, and what they would cost on the API | whether each subscription is worth its fee |
| Plans and fees | not modeled | a dated catalog of 11 subscriptions with sources; Codex's plan detected from its logs |
| Billing model | not distinguished | quota, credits at API rates, and your own key are reported differently |
| Reports | daily, monthly, per session, live dashboards, leaderboards | one screen: the return, per subscription and per agent |
| Agents | 14 or more | 16 (see below) |

Use a tracker for the detail. agentroi answers the one question they leave to you.

## Supported agents

| Agent | Where the data comes from | Notes |
| --- | --- | --- |
| Claude Code | `~/.claude/projects/**/*.jsonl`, `~/.config/claude`, `$CLAUDE_CONFIG_DIR` | Deduplicated by message id and request id across resumed sessions and subagents |
| Codex CLI | `$CODEX_HOME/sessions`, `archived_sessions` | Per-turn deltas; repeated token counts and history replayed into forks are skipped |
| Gemini CLI | `~/.gemini/tmp/*/chats/session-*.json(l)` | Gemini 3.6 and 3.8 Flash are priced at the 2026 rate before 2027-01-01 and the doubled rate after |
| Antigravity | `~/.gemini/antigravity*/conversations/*.db`, `~/.config/antigravity/conversations`, `$ANTIGRAVITY_DATA_DIR` | Protobuf in SQLite; a call logged as a step, a generation and a retry is counted once |
| Qwen Code | `~/.qwen/projects/*/chats/**/*.jsonl` | Archived chats counted once |
| Kimi Code | `~/.kimi/sessions/**/wire.jsonl`, `~/.kimi-code/sessions/**/wire.jsonl`, `$KIMI_DATA_DIR` | Kimi Code's per-session running totals are skipped; `kimi-for-coding` is priced as K2.5 before 2026-04-20 and K2.6 after |
| ZCode | `~/.zcode/cli/db/db.sqlite`, `$ZCODE_HOME` | Completed calls only; the session table, which holds project paths, is not read |
| GitHub Copilot CLI | `~/.copilot/session-state/*/events.jsonl` | Per-call receipts when present, otherwise per-run totals |
| opencode | `~/.local/share/opencode/opencode.db`, older `storage/message` | |
| Cline, Roo Code, Kilo Code | `tasks/*/ui_messages.json` in the VS Code, Cursor, Windsurf, VSCodium and Kiro extension storage | |
| Grok Build CLI (formerly Cursor) | `~/.grok/sessions/**/updates.jsonl` | |
| Factory Droid | `~/.factory/sessions/**/*.settings.json` | Session totals, dated at session start |
| Goose | `sessions.db` | Session totals, no cache split |
| Aider | the `--analytics-log` file (`$AIDER_ANALYTICS_LOG` or `~/.aider/analytics.jsonl`) | The chat history file rounds to thousands, so it is not used |

Not counted, because their usage is not on disk in a form that can be read: Cursor IDE, Windsurf and Devin Desktop, Devin in the cloud, Amp, Kiro, Warp, Augment, Zed and Jules. `agentroi plans` says why for each.

## Privacy

- agentroi only reads. It never changes an agent's files. It writes only to its own config (`set`) and its user cache directory: the price snapshot (`prices update`), the API value per day and subscription (`history.json`), and the Claude Code limits the status line receives (`claude-quota.jsonl`).
- Nothing leaves your machine. The one network call is `agentroi prices update`, which downloads LiteLLM's public price table from GitHub. There is no telemetry.
- The report shows token counts, model names and dollar amounts. Prompts, code and project names are never read into it.

## Limits

- Agents that log session or turn totals (Copilot without receipts, Droid, Goose, Grok Build) are priced at base rates: a total cannot tell which requests crossed a long-context tier, so their value is a floor.
- A model the price table does not know is priced from the agent's own logged cost if it wrote one, and otherwise counts as $0 with a warning under the agent.
- Fast mode on a model without a published fast price is priced at the standard rate and flagged as an underestimate.
- Older Copilot CLI sessions without per-call receipts only write usage when the session ends, so a session that is still open, or was killed, is missing until then.
- Plan prices come from each vendor's pricing page on the date in `agentroi plans`. Google AI's USD prices come from third-party pages, because Google's own page showed only local currency.

## Prices and plans go stale

Both catalogs are dated. `agentroi prices update` stores a fresh LiteLLM snapshot in your user cache directory, and `--prices FILE` layers your own per-token prices on top, field by field. Plan prices live in [`internal/plans/plans.json`](internal/plans/plans.json) with a source URL for each subscription; a pull request with a newer source is welcome.

## Development

```sh
go test -race ./...
golangci-lint run
go run ./tools/genprices    # refresh the embedded price snapshot from LiteLLM
vhs demo/demo.tape          # re-record the demo from made-up logs
```

CI runs the tests on macOS and Linux and the linter on every push. Pushing a `vX.Y.Z` tag runs GoReleaser, which builds for macOS, Linux and Windows, signs the checksums with cosign, attaches SBOMs and updates the Homebrew cask in [kanywst/homebrew-tap](https://github.com/kanywst/homebrew-tap).

## License

[MIT](LICENSE)
