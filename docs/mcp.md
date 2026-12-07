# MCP

`xianyu mcp` runs a model context protocol server on stdin and stdout, so an
agent harness can read the marketplace with the person's own session.

```bash
xianyu mcp
```

Each tool is the matching command line. The tool output is the JSON the command
prints, so the two cannot drift.

## Tools

| tool | mirrors | notes |
|---|---|---|
| `search` | `xianyu search` | returns `{items, page, total, ...}`; takes the whole filter set (`personal`, `appraised`, `free_shipping`, `good_shop`, `new`, `curated`, `resell`, `days`, `region`) and an optional `currency` |
| `item_show` | `xianyu item` | the full listing, seller included; optional `agent` for its buy links |
| `user_show` | `xianyu user show` | a seller's public profile |
| `user_items` | `xianyu user items` | a seller's live listings; optional `currency` |
| `me_show` | `xianyu me show` | the logged-in account |
| `me_listings` | `xianyu me listings` | the account's own listings; optional `currency` |
| `me_favorites` | `xianyu me favorites` | the account's favorites; optional `currency` |
| `auth_status` | `xianyu auth status` | local unless `check` is set |
| `agent_link` | `xianyu agent` | takes `item`, and optionally `agent` and `reverse`; needs no session |

A boolean argument is sent as the bare flag. An argument you leave out stays at
its default, and `false` sends nothing rather than turning a filter on.

Only reads are tools. Logging in changes a credential, and write paths change
the account or reach another person, so they stay with the person at the
terminal. A withheld tool says so when an agent asks for it, rather than
failing silently.

## Install

```bash
xianyu mcp install claude-code   # ~/.claude.json
xianyu mcp install codex         # ~/.codex/config.toml
xianyu mcp install cursor        # ~/.cursor/mcp.json
```

The entry points at the running executable, so a binary outside `PATH` still
works. Other entries in the file are left alone, comments included, and a
second run reports `unchanged`. `--profile` picks the profile the server acts
as.

## The same limits apply

An MCP tool call is one command: it passes the same gate, shares the same
cooldown, and counts against the same 40-request budget. A cooldown refuses
every tool call, header-only ones included, so an agent cannot retry its way
through a block.
