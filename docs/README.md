# xianyu-cli docs

`xianyu` is a terminal client for xianyu (闲鱼, goofish): search the catalog,
open a listing, read a seller, and read your own account, all from your own
session. One self-contained Go binary, JSON by default.

The published guides live at [xianyu.micr.dev/docs](https://xianyu.micr.dev/docs);
this directory is their source.

| page | what it covers |
|---|---|
| [install.md](install.md) | the install channels, `doctor`, where the files live |
| [authentication.md](authentication.md) | qr login, cookie import, the session engine, profiles |
| [commands.md](commands.md) | every command and its flags, with examples |
| [output.md](output.md) | formats, the listing shape, the error envelope, exit codes |
| [currency.md](currency.md) | `--currency`, the rate block, caching and failure |
| [agents.md](agents.md) | `xianyu agent`: shopping-agent links, the template table, reverse |
| [mcp.md](mcp.md) | the read-only tools and `mcp install` |
| [staying-unblocked.md](staying-unblocked.md) | pacing, the shared cooldown, what to do after a block |
| [troubleshooting.md](troubleshooting.md) | exit codes by symptom, common failures |
| [cli-spec.md](cli-spec.md) | the interface contract: flags, exit codes, endpoints |

## The shortest path

```bash
curl -fsSL https://xianyu.micr.dev/install.sh | sh
xianyu auth login
xianyu search "iphone 15" --price-to 3000 --format pretty
```

From a checkout instead: `make build && ./bin/xianyu auth login`.

## What it will not do

Password and SMS login, captcha solving, publishing or editing listings, chat,
and a watch engine. The CLI is a reader with a login, and the write paths it
leaves out are the ones whose failure mode is worse than their absence.

## Unofficial

goofish publishes no API. This talks to the same mtop gateway the web client
does, so it can break when goofish changes something. When it does, the CLI
fails with exit `7` and a prefilled issue link rather than returning nothing.
