# xianyu-cli command contract

This file is the promise the CLI makes to scripts. It restates what the code
enforces; when the two disagree, the code is wrong.

## Invocation

```
xianyu [global flags] <noun> [<verb>] [args] [flags]
```

Noun-verb throughout. No catch-all command and no abbreviations. A noun with no
verb prints its help and exits 0; an unknown verb under a noun is exit 2 with a
"Did you mean ...?" suggestion.

## Global flags

| flag | default | meaning |
|---|---|---|
| `--profile NAME` | config default, else `default` | which profile acts (`XIANYU_PROFILE`) |
| `--format json\|jsonl\|pretty\|toon` | `json` | stdout rendering |
| `--no-color` | off | also honours `NO_COLOR`, `TERM=dumb`, non-TTY |
| `--error-format text\|json` | `text` | stderr error rendering (`XIANYU_ERROR_FORMAT`) |
| `--no-input` | off | never prompt; missing input is exit 2 |
| `--debug` | off | one line per request/response on stderr, secrets redacted |
| `--currency CODE` | config `currency`, else CNY | convert prices into CODE; CNY means no conversion and no network call |
| `-h, --help`, `--version` | | |

## Output

- `json`: one document, two-space indent, HTML not escaped.
- `jsonl`: one item per line for every list command (`search`, `user items`,
  `me listings`, `me favorites`); a single-object command is one line. An empty
  list still prints its envelope once, so the page and total are not lost.
- `pretty`: a per-command human rendering, then a short hint line where one
  helps (next page, results reported). Colour only when stdout is a TTY.
- `toon`: the JSON field names, compacted for model context.

A command that produced a result prints it even when it then fails (the
cooldown refusal prints nothing, because there is no result).

## Exit codes

| code | meaning |
|---|---|
| 0 | success, including nothing to report |
| 1 | generic failure |
| 2 | usage: bad flags, bad id, page or request cap, cancelled prompt |
| 3 | auth: no session, rejected session, or an mtop token error twice |
| 4 | not found: item, user |
| 5 | blocked: any risk-control refusal, or any request during the cooldown |
| 6 | network or timeout |
| 7 | API changed: known endpoint, unexpected shape |
| 130 | interrupted |

## Command flags

| command | flags |
|---|---|
| `search` | `--price-from`, `--price-to` (yuan), `--order relevance\|newest\|price_low_to_high\|price_high_to_low`, `--personal`, `--free-shipping`, `--days`, `--page` (from 1), `--pages` (1..5), `--limit` |
| `item` | `--seller` (pretty only) |
| `user items`, `me listings`, `me favorites` | `--page` (from 1), `--limit` (1..50, the page size: `--page 2 --limit 5` is rows 6-10) |
| `auth login` | `--cookies FILE`, `--cookies-stdin`, `--timeout`, `--service`, `--no-service`, `--domain` |
| `auth service` | `run`, `enable`, `disable`, `status`, `stop`; `enable`/`disable` print one JSON document |
| `auth status` | `--check` |
| `auth logout`, `profile remove`, `cooldown clear` | `--yes` |
| `config set` | four keys (`default_profile`, `request_interval`, `proxy`, `currency`); validated before writing: interval floor 350ms, proxy without credentials, a three-letter currency code, known keys only. Values are strings, so a profile named `true` stays a name |

## Listing fields

Search rows and list rows share the `Item` shape. The fields a search row can
fill come from its `fishTags` badges, named by `labelId` and never by their
badge row: `condition`, `brand`, `model`, `storage`, `uploaded` and
`dropped_at`, `price_drop`, `wants`. Everything else stays in `labels` as
`credit` (919), `seller_badge` (750: `回复超快`, `百分百好评`), `old_price`
or `tag` for an id the CLI does not know. `seller_id` is the numeric `userId`
and is empty on search, which only sends an encrypted
handle in `seller_ref`. `item` fills the rest from `itemDO` and `sellerDO`.

## Prices in another currency

`--currency CODE` (or `config set currency CODE`) adds converted amounts next to
the yuan ones. The yuan fields never change.

- `price_converted` and `original_price_converted` are `{amount, currency}` per
  row, present only when a conversion was asked for and the amount is not zero.
- One `rate` block per response: `{currency, rate, date, source}`. `rate` is how
  many units of `currency` one yuan buys, `date` is the reference day, and
  `source` is `fresh`, `cache` or `stale_cache`.
- Amounts are rounded once, to the currency's own precision: two decimals, or a
  whole number for JPY, KRW, ISK, VND and CLP.
- The rate comes from `https://api.frankfurter.dev` (ECB reference rates, no
  key) and is cached in the state dir for 12 hours. A failed fetch with a cache
  in place uses the cache and says so on stderr; a failed fetch with no cache is
  exit 6, never an unconverted price dressed as a converted one.
- A code that is not three letters is exit 2 before any request. A well-formed
  code the table does not carry is exit 6, with the list it does carry.

## MCP tools

`search`, `item_show`, `user_show`, `user_items`, `me_show`, `me_listings`,
`me_favorites`, `auth_status`. Each is the matching command line, so the tool
output is the command's JSON. Write and interactive commands are withheld and
explain why when asked for.

`search`, `item_show`, `user_items`, `me_listings` and `me_favorites` take an
optional `currency` argument, passed through as `--currency`.

## Endpoints

Every request is `POST https://h5api.m.goofish.com/h5/<api>/1.0/`, the JSON
payload in a `data` form field, and an MD5 `sign` over
`token&t&appKey&data`. The token is the `_m_h5_tk` cookie up to its first
underscore. `XIANYU_BASE_URL` moves the gateway for tests only.

| command | mtop api | notes |
|---|---|---|
| the session engine before each rotation, `doctor`'s gateway check | `mtop.taobao.idlehome.home.webpc.feed` | goofish's guest-safe home feed, the only call that rotates `_m_h5_tk` without replacing `cookie2` |
| `search` | `mtop.taobao.idlemtopsearch.pc.search` | one page per call; `--pages` bounds it at 5 |
| `item` | `mtop.taobao.idle.pc.detail` | the only answer with the numeric `userId` |
| `user show`, `me show` | `mtop.idle.web.user.page.head` | the profile header; `me show` proves the answer names the session's own id, so it doubles as the session check |
| `user items`, `me listings` | `mtop.idle.web.xyh.item.list` | paged listings; `user items` passes the seller's id, `me listings` the session's |
| `me favorites` | `mtop.taobao.idle.web.favor.item.list` | the account's favorites, paged |
| `auth login` | `passport.goofish.com` | qr generate, poll and exchange over plain HTTP; no mtop until the cookies are exchanged |
| the rate host | `https://api.frankfurter.dev` | plain HTTP, no session, no cookie, no key |

The sign covers the exact JSON bytes sent in `data`; nothing re-encodes them
between signing and the wire. The Cookie header comes back from the session
engine after each call, so a rotated token is picked up in the same command.

## Hosts outside goofish

One: the rate host. `api.frankfurter.dev` is fetched over plain HTTP with its
own client. It is never sent a goofish cookie, never goes through the session
engine, is never paced by the goofish gate and never counts against the request
budget. CNY asks for no call at all.

## Limits the CLI enforces

| limit | value | reason |
|---|---|---|
| request interval | 2 s default, floor 350 ms, up to 1 s jitter | one pacing file shared by every process |
| cooldown after a block | 3 h, lifted by `cooldown clear` | a retry extends the block |
| requests per command | 40 | one command, one mcp tool call |
| `search --pages` | 5 | search is the most defended endpoint |
| list page size | 50 | goofish's own bound |

None of them has a flag to turn it off.
