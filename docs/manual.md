# agentroi manual

English | [日本語](manual.ja.md) | [README](../README.md)

## Usage limits and the plan that fits

Codex writes how much of its 5-hour and weekly limits you have used into its session logs, and agentroi shows the peak under the subscription. Claude Code hands its limits only to the status line command, so to record them, point the status line at agentroi in `~/.claude/settings.json`:

```json
{ "statusLine": { "type": "command", "command": "agentroi statusline" } }
```

It prints the last return and the limits (`roi 4.9x · 5h 23% · 7d 41%`) and logs each change. Once a weekly reading is in the window, the report scales the weekly peak to every Claude plan (Max is 5x Pro's weekly limit, Ultra 10x) and names the cheapest one that stays under 80%.

## History

Claude Code deletes transcripts after 30 days by default. Every report without `--agent` keeps the API value of each whole day in agentroi's cache, and a day older than four weeks is never lowered when its logs thin out. `agentroi history` shows the months side by side, against the plans you have set today.

## How the value is calculated

- API value is tokens × the provider's pay-as-you-go price for that model, from a snapshot of [LiteLLM's price table](https://github.com/BerriAI/litellm/blob/main/model_prices_and_context_window.json). Cache reads, 5-minute and 1-hour cache writes, long-context tiers (over 100k, 200k or 272k tokens, where the model's price sheet has one), Claude fast mode and the 1.1x US-only inference surcharge are priced separately. Local models (Ollama, LM Studio) count as $0.
- Per month is the window's value × 30.44 ÷ days in the window. With the default 30 days, that is your current pace.
- Return is API value per month ÷ fee per month. The headline adds up every subscription that has a fee.

`agentroi prices update` stores a fresh LiteLLM snapshot in your user cache directory, and `--prices FILE` puts your own per-token prices on top, field by field.

## How each subscription bills

| Billing | Subscriptions |
| --- | --- |
| Quota | Claude, ChatGPT (Codex), Google AI (Gemini CLI, Antigravity), Grok, Factory (Droid), opencode Go, Qwen, Kimi (Kimi Code), Z.ai GLM Coding Plan (ZCode) |
| Credits at API rates | GitHub Copilot (since 2026-06-01) |
| Your own API key | Cline, Roo Code, Kilo Code, Goose, Aider |

opencode is a router, so its usage goes where it was billed: to opencode Go through opencode's own providers, to Copilot through the Copilot provider, and to your own key otherwise. ZCode works the same way: Z.ai's own providers count toward the GLM Coding Plan, and a provider you set up with your own key counts as your own spend. Cline requests sent through the Claude Code provider are left to Claude Code, so nothing is counted twice.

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

## What agentroi writes

- `~/.config/agentroi/config.json`: your plans, written by `set`.
- The user cache directory: the price snapshot (`prices update`), the API value per day and subscription (`history.json`), and the Claude Code limits the status line receives (`claude-quota.jsonl`).

## More limits

- Fast mode on a model without a published fast price is priced at the standard rate and flagged as an underestimate.
- Older Copilot CLI sessions without per-call receipts only write usage when the session ends, so a session that is still open, or was killed, is missing until then.
