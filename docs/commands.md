# Commands

The interface is noun-verb: `xianyu [global flags] <noun> [<verb>] [args]
[flags]`. A noun with no verb prints its help and exits `0`. An unknown verb is
exit `2` with a suggestion.

Use `xianyu search "Alpha M65" --guest --limit 5` to search through Hubbuy
without a profile. Pass a result id to `xianyu item ID --guest` for the
public listing on Fishgoo. Both commands need Chrome or Chromium installed.
Guest search supports the first batch only. Omit filters and `--seller`.
For manual browsing without a profile, see [guest browsing](agents.md#guest-browsing).

The exhaustive flag table, the exit codes and the output contract live in
[cli-spec.md](cli-spec.md). This page is the guided tour.

## Global flags

`--profile`, `--format json|jsonl|pretty|toon`, `--no-color`,
`--error-format text|json`, `--no-input`, `--debug` and `--currency CODE` work
on every command. Defaults and environment variables: [CLI-spec.md
§ global flags](cli-spec.md#global-flags).

`--version` prints the build version. There is no `version` command.

## search

```bash
xianyu search [text...] [flags]
```

Keyword search against the mtop search endpoint, with the filters the app has:
the checkbox filters its own filter panel offers, the price and age ranges, the
sort orders, and the place picker.

| flag | meaning |
|---|---|
| `--price-from`, `--price-to` | price bounds in yuan (floats) |
| `--order` | `relevance`, `newest`, `price_low_to_high`, `price_high_to_low`, `price_drop`, `credit` |
| `--personal` | 个人闲置: only private sellers (`filterPersonal`) |
| `--appraised` | 验货宝: sold through the inspection service (`filterAppraise`) |
| `--free-shipping` | 包邮: free delivery (`filterFreePostage`) |
| `--good-shop` | 超赞鱼小铺: top-rated fish shop sellers (`filterHighLevelYxpSeller`) |
| `--new` | 全新: brand new (`filterNew`) |
| `--curated` | 严选: curated listings (`inspectedPhone`) |
| `--resell` | 转卖: resale of a recent purchase (`filterOneKeyResell`) |
| `--days N` | only listings published in the last N days (`publishDays`); the site offers 3, 7 and 14 |
| `--region P[/C[/A]]` | only listings from a place, in Chinese: `浙江`, `浙江/杭州`, `浙江/杭州/西湖区` |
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
xianyu search 显卡 --free-shipping --days 7 --region 浙江/杭州
xianyu search 手机 --new --appraised --curated --order credit
```

The response is `{query, page, per_page, total, next_page, items: [...]}`. A
search row carries only what the search page shows; see
[output.md](output.md#a-listing) for the fields it leaves empty.

## item

```bash
xianyu item ID [--seller]
```

One listing's detail: the price of record, the original price, the structured
spec lines (condition, brand, model, storage and the rest), the description,
the photos, the location, the delivery fee, the quantity, the listing's own
video and the seller. `ID` is a bare goofish id or a
`www.goofish.com/item?id=...` URL.

`--agent NAME[,NAME...]` adds an `agent_links` array, one `{agent, name, url,
note}` per named agent, and one line per link in pretty output. With no
`--agent`, the config's `default_agent` applies. The link is built locally, so
the flag adds no request. Names are the ones `xianyu agent` lists.

`shipping_fee` is what delivery costs, and `0` is 包邮; `free_shipping` says the
same thing as a boolean. `quantity` is how many units are for sale, `video`
carries the clip's `play_url` and `cover`, and `appraised` marks a listing sold
through 验货宝.

Detail is the only command that returns the numeric `seller_id` that `user
show` and `user items` take. `--seller` adds the seller block to pretty output;
the item's own seller fields are always in the JSON.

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

Your own profile, your own listings, and the items you have favorited. The same
paging bounds as `user items`.

## auth

```bash
xianyu auth login        [flags]
xianyu auth status       [--check]
xianyu auth refresh
xianyu auth logout       [--yes]
xianyu auth service      enable | disable | status
```

| flag | meaning |
|---|---|
| `--cookies FILE` | import a cookie export instead of showing a qr code |
| `--cookies-stdin` | read the export from stdin |
| `--domain HOST` | accept cookies from one extra host (default `www.goofish.com`) |
| `--timeout D` | how long to wait for the qr scan (default `3m`) |
| `--service` / `--no-service` | enable background renewal after the login, or skip it, without asking |

`--cookies` and `--cookies-stdin` are exclusive, as are `--service` and
`--no-service`. `auth status --check` checks the account identity. An
inconclusive check omits `session_valid` and reports `check_error` and `reason`.
Without `--check`, status reads local metadata. `auth logout` never prompts,
so its `--yes` is only for symmetry. `auth refresh` also moves saved logins to
the current proxy. `auth service` controls background renewal, which is shared
with other tools that use Galleton.

The QR flow, the export formats and the session engine:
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

Five keys, validated before anything is written:

| key | value |
|---|---|
| `default_profile` | the profile a command acts as when `--profile` is absent |
| `request_interval` | the gap between two mtop calls (`2s` by default, floor `350ms`) |
| `proxy` | an `http(s)` or `socks5(h)` proxy for goofish traffic, never with credentials |
| `currency` | convert prices into this code (`EUR`, `USD`, `JPY`...; `CNY` means no conversion) |
| `default_agent` | the shopping agent `xianyu agent` links when `--agent` is absent |

Values are strings, so a profile named `true` stays a name. `config.toml` is
world-readable, so a proxy with credentials goes in `XIANYU_PROXY` instead, and
`config set` refuses one.

## doctor

```bash
xianyu doctor
```

Five checks, one line each: config, proxy, cooldown, gateway, session. While a
cooldown lasts it skips the network checks and exits `5`; any other failed check
is exit `1`.

## cooldown

```bash
xianyu cooldown
xianyu cooldown clear [--yes]
```

Shows the shared cooldown: whether goofish blocked requests, since when, until
when, how long is left, the cause and the request interval. `clear` lifts it
early. Only clear it once goofish works normally in your browser.

## mcp

```bash
xianyu mcp
xianyu mcp install claude-code|codex|cursor
```

Serves the read commands over MCP on stdin/stdout, or writes the server entry
into a harness's config. Details: [mcp.md](mcp.md).

## completion

```bash
xianyu completion bash|zsh|fish|powershell
```

Writes a completion script to stdout.

```bash
xianyu completion zsh  > "${fpath[1]}/_xianyu"
xianyu completion bash > /etc/bash_completion.d/xianyu
xianyu completion fish > ~/.config/fish/completions/xianyu.fish
```

## agent

```bash
xianyu agent ITEM [--agent NAME[,NAME...]] [--reverse]
```

Turns a listing into shopping-agent links (Superbuy, KakoBuy, ACBuy, Sugargoo,
OrientDig, OopBuy and more), or reads an agent link back into the listing.

`ITEM` is a goofish item id, a goofish or `2.taobao.com` item URL, or an
`m.tb.cn` share link. A share link is followed once, with no cookie and no
session, to learn the id it names.

| flag | value |
|---|---|
| `--agent` | agents to link, repeatable or comma separated; default every agent, or `default_agent` from the config |
| `--reverse` | read an agent link back into its item id and url |

With no `--agent` the command prints every agent in table order. An unverified
row carries a note that opens `unverified:` and names the check that failed.
Links carry no referral or affiliate code. No session is needed.

```bash
xianyu agent 1045171414271 --agent superbuy,kakobuy --format pretty
xianyu agent --reverse "https://www.acbuy.com/product?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"
```

The table of agents and their templates is in [agents.md](agents.md).
