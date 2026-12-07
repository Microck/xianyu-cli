# mcp

`xianyu mcp` runs a model context protocol server on stdin and stdout, so an
agent harness can read the marketplace with the person's own session.

```bash
xianyu mcp
```

each tool is the matching command line. the tool output is the json the command
prints, so the two cannot drift.

## tools

| tool | mirrors | notes |
|---|---|---|
| `search` | `xianyu search` | returns `{items, page, total, ...}`; takes an optional `currency` |
| `item_show` | `xianyu item` | the full listing, seller included |
| `user_show` | `xianyu user show` | a seller's public profile |
| `user_items` | `xianyu user items` | a seller's live listings; optional `currency` |
| `me_show` | `xianyu me show` | the logged-in account |
| `me_listings` | `xianyu me listings` | the account's own listings; optional `currency` |
| `me_favorites` | `xianyu me favorites` | the account's favorites; optional `currency` |
| `auth_status` | `xianyu auth status` | local unless `check` is set |

only reads are tools. logging in changes a credential, and write paths change
the account or reach another person, so they stay with the person at the
terminal. a withheld tool says so when an agent asks for it, rather than
failing silently.

## install

```bash
xianyu mcp install claude-code   # ~/.claude.json
xianyu mcp install codex         # ~/.codex/config.toml
xianyu mcp install cursor        # ~/.cursor/mcp.json
```

the entry points at the running executable, so a binary outside `PATH` still
works. other entries in the file are left alone, comments included, and a
second run reports `unchanged`. `--profile` picks the profile the server acts
as.

## the same limits apply

an mcp tool call is one command: it passes the same gate, shares the same
cooldown, and counts against the same 40-request budget. a cooldown refuses
every tool call, header-only ones included, so an agent cannot retry its way
through a block.
