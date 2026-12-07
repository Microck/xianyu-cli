# xianyu-cli docs

`xianyu` is a terminal client for xianyu (闲鱼, goofish): search the catalog,
open a listing, read a seller, and read your own account, all from your own
session. one self-contained Go binary, json by default.

| page | what it covers |
|---|---|
| [install.md](install.md) | build from source, `go install`, `doctor`, where the files live |
| [authentication.md](authentication.md) | qr login, cookie import, the session engine, profiles |
| [commands.md](commands.md) | every command and its flags, with examples |
| [output.md](output.md) | formats, the listing shape, the error envelope, exit codes |
| [currency.md](currency.md) | `--currency`, the rate block, caching and failure |
| [mcp.md](mcp.md) | the read-only tools and `mcp install` |
| [staying-unblocked.md](staying-unblocked.md) | pacing, the shared cooldown, what to do after a block |
| [troubleshooting.md](troubleshooting.md) | exit codes by symptom, common failures |
| [cli-spec.md](cli-spec.md) | the interface contract: flags, exit codes, endpoints |

## the shortest path

```bash
git clone https://github.com/Microck/xianyu-cli && cd xianyu-cli
make build && ./bin/xianyu auth login
./bin/xianyu search "iphone 15" --price-to 3000 --format pretty
```

## what it will not do

password and sms login, captcha solving, publishing or editing listings, chat,
and a watch engine. the cli is a reader with a login, and the write paths it
leaves out are the ones whose failure mode is worse than their absence.

## unofficial

goofish publishes no api. this talks to the same mtop gateway the web client
does, so it can break when goofish changes something. when it does, the cli
fails with exit `7` and a prefilled issue link rather than returning nothing.
