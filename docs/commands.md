# commands

The interface is noun-verb: `xianyu [global flags] <noun> [<verb>] [args]
[flags]`. A noun with no verb prints its help and exits `0`. An unknown verb is
exit `2` with a suggestion.

Every command that reads goofish needs a logged-in session, search included.

The exhaustive flag table, the exit codes and the output contract live in
[cli-spec.md](cli-spec.md). This page is the guided tour.

## global flags

`--profile`, `--format json|jsonl|pretty|toon`, `--no-color`,
`--error-format text|json`, `--no-input`, `--debug` and `--currency CODE` work
on every command. Defaults and environment variables: [cli-spec.md
§ global flags](cli-spec.md#global-flags).

`--version` prints the build version. There is no `version` command.

## search

```bash
xianyu search [text...] [flags]
```

Keyword search against the mtop search endpoint, with the filters the app has.

| flag | meaning |
|---|---|
| `--price-from`, `--price-to` | price bounds in yuan (floats) |
| `--order` | `relevance`, `newest`, `price_low_to_high`, `price_high_to_low` |
| `--personal` | only private sellers |
| `--free-shipping` | only listings that post for free |
| `--days N` | only listings published in the last N days |
| `--page N` | first result page (from 1) |
| `--pages N` | how many pages to fetch, 1 to 5 |
| `--limit N` | stop after N items; `0` keeps whole pages |

`--pages` is capped at 5 because every page is one more request to goofish's
most defended endpoint, and bursts get an account blocked. Continue later with
`--page`.

```bash
xianyu search "iphone 15" --price-to 3000 --order newest
xianyu search 机械键盘 --price-from 200 --personal --limit 10
xianyu search 相机 --pages 2 --order price_low_to_high
```

the response is `{query, page, per_page, total, next_page, items: [...]}`. a
search row carries only what the search page shows; see
[output.md](output.md#a-listing) for the fields it leaves empty.

## item

```bash
xianyu item ID [--seller]
```

one listing's detail: the price of record, the original price, the structured
spec lines (condition, brand, model, storage and the rest), the description,
the photos, the location and the seller. `ID` is a bare goofish id or a
`www.goofish.com/item?id=...` url.

detail is the only command that returns the numeric `seller_id` that `user
show` and `user items` take. `--seller` adds the seller block to pretty output;
the item's own seller fields are always in the json.

```bash
xianyu item 1082899415753
xianyu item https://www.goofish.com/item?id=1082899415753 --seller --format pretty
```

## user

```bash
xianyu user show ID
xianyu user items ID [--page N] [--limit N]
```

`seller` is the account that posted an item. `user show` prints the public
profile: nick, city, listing count, 24 hours reply rate, good rate, credit tags
and level. `user items` lists that seller's live listings.

`--page` starts at 1 and `--limit` is the page size, 1 to 50, not a total:
`--page 2 --limit 5` is rows 6 to 10.

## me

```bash
xianyu me show
xianyu me listings [--page N] [--limit N]
xianyu me favorites [--page N] [--limit N]
```

your own profile, your own listings, and the items you have favorited. the same
paging bounds as `user items`.

## auth

```bash
xianyu auth login        [flags]
xianyu auth status       [--check]
xianyu auth refresh
xianyu auth logout       [--yes]
xianyu auth service      run | enable | disable | status | stop
```

| flag | meaning |
|---|---|
| `--cookies FILE` | import a cookie export instead of showing a qr code |
| `--cookies-stdin` | read the export from stdin |
| `--domain HOST` | accept cookies from one extra host (default `www.goofish.com`) |
| `--timeout D` | how long to wait for the qr scan (default `3m`) |
| `--service` / `--no-service` | enable background renewal after the login, or skip it, without asking |

`--cookies` and `--cookies-stdin` are exclusive, as are `--service` and
`--no-service`. `auth status --check` asks the engine and goofish and proves the
session; without it, the command touches nothing. `auth logout` never prompts,
so its `--yes` is only for symmetry.

the qr flow, the export formats and the session engine:
[authentication.md](authentication.md).

## profile

```bash
xianyu profile list
xianyu profile use NAME
xianyu profile remove NAME [--yes]
```

`list` prints each profile with its session, the account it belongs to and
whether it is the default. `use` makes one the default. `remove` deletes the
session and the config entry, and asks unless `--yes` is given.

## config

```bash
xianyu config path
xianyu config list
xianyu config get KEY
xianyu config set KEY VALUE
```

four keys, validated before anything is written:

| key | value |
|---|---|
| `default_profile` | the profile a command acts as when `--profile` is absent |
| `request_interval` | the gap between two mtop calls (`2s` by default, floor `350ms`) |
| `proxy` | an `http(s)` or `socks5(h)` proxy for goofish traffic, never with credentials |
| `currency` | convert prices into this code (`EUR`, `USD`, `JPY`...; `CNY` means no conversion) |

values are strings, so a profile named `true` stays a name. `config.toml` is
world-readable, so a proxy with credentials goes in `XIANYU_PROXY` instead, and
`config set` refuses one.

## doctor

```bash
xianyu doctor
```

five checks, one line each: config, proxy, cooldown, gateway, session. while a
cooldown lasts it skips the network checks and exits `5`; any other failed check
is exit `1`.

## cooldown

```bash
xianyu cooldown
xianyu cooldown clear [--yes]
```

shows the shared cooldown: whether goofish blocked requests, since when, until
when, how long is left, the cause and the request interval. `clear` lifts it
early. only clear it once goofish works normally in your browser.

## mcp

```bash
xianyu mcp
xianyu mcp install claude-code|codex|cursor
```

serves the read commands over MCP on stdin/stdout, or writes the server entry
into a harness's config. details: [mcp.md](mcp.md).

## completion

```bash
xianyu completion bash|zsh|fish|powershell
```

writes a completion script to stdout.

```bash
xianyu completion zsh  > "${fpath[1]}/_xianyu"
xianyu completion bash > /etc/bash_completion.d/xianyu
xianyu completion fish > ~/.config/fish/completions/xianyu.fish
```
