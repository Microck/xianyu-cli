# output

commands print json by default. errors go to stderr, so a script can read
stdout and check `$?` independently.

## formats

| `--format` | what it prints |
|---|---|
| `json` | one document, two-space indent, html not escaped |
| `jsonl` | one item per line for every list command; a single-object command is one line. an empty list still prints its envelope once, so the page and total are not lost |
| `pretty` | a per-command table, then a short hint line where one helps (next page, the rate used) |
| `toon` | the same field names, compacted for model context |

colour follows `NO_COLOR`, `TERM=dumb` and a piped stdout, and `--no-color`
switches it off explicitly.

## a listing

search rows and list rows share the `Item` shape. a search row carries what the
search page shows, not the detail page's full spec, so several fields stay empty
there.

| field | where it comes from |
|---|---|
| `id`, `title`, `price`, `currency`, `price_text`, `url` | every listing command |
| `price_converted`, `original_price_converted` | only with `--currency` or `config currency`: `{amount, currency}` next to the yuan fields, which stay untouched |
| `condition`, `brand`, `model`, `storage` | the `fishTags` badges on search (`成色`, `品牌`, `型号`, `存储容量`), the `itemLabelExtList` spec lines on `item` |
| `uploaded` | only the publish-age badge (`"3小时前发布"`, `labelId 752`); a spec badge never fills it |
| `dropped_at`, `price_drop` | the price-cut badges (`"25分钟前降价"`, `"累计降价15%"`) |
| `wants` | the `"26人想要"` badge |
| `labels` | every badge with no field of its own: `credit` (`"卖家信用极好"`), `seller_badge` (`"回复超快"`, `"百分百好评"`), `old_price`, and `tag` for one the cli cannot identify (`"有线"`) |
| `seller_id` | the numeric `userId` on `item` and the listing pages; empty on search |
| `seller_ref` | search only: the opaque handle search sends instead of an id. not a `userId`, and no command accepts it |
| `images`, `created_at` | search and listing pages |
| `description`, `status`, `views`, `collected` | `item` only |
| `location` | `item` only: the seller's publish city |
| `original_price` | the price before a cut; `item` reads `originalPrice` (and the older `oriPrice`), search reads the row's original price or its old-price badge |

a badge is named by its `labelId`, not by the row it prints on. row `r2` holds
condition, brand and connection type as well as the publish age, so reading the
row was what once put `有线` under `uploaded`. a badge with an unknown id keeps
its text as a neutral `tag` label instead of being guessed into a field.

search answers carry only an opaque seller handle, never the numeric `userId`,
so a search row leaves `seller_id` empty and puts the handle in `seller_ref`.
`user show` and `user items` need the numeric id, which the `item` call returns.

## a seller

`user show` and the seller block of `item` share the `Seller` shape: `id`,
`nick`, `city`, `items` (listing count), `reply_ratio` and `good_rate` as
percentages, `zhima` (verified identity), `tags` (credit tags), `level`, and
`url`. the paged listing commands add `listings`, `page` and `next_page` to the
same object.

## the rate block

a response whose prices were converted carries one `rate` at the top level,
shared by every row: `{currency, rate, date, source}`. `rate` is how many units
of `currency` one yuan buys, `date` is the ecb reference day, and `source` is
`fresh`, `cache` or `stale_cache`. see [currency.md](currency.md).

## errors

errors are readable text by default. for scripts, ask for the envelope:

```bash
xianyu --error-format json item 42
```

```json
{
  "code": 4,
  "category": "not_found",
  "retryable": false,
  "message": "no item with that id",
  "http_status": 200,
  "endpoint": "mtop.taobao.idle.pc.detail/1.0",
  "suggested_commands": ["xianyu search ..."]
}
```

`category` is stable and worth branching on; the prose in `message` is not. for
an api change the envelope also carries a prefilled `issue_url`, so filing a
report is one click and needs no argument values, which the cli never includes.

## exit codes

| code | meaning |
|---|---|
| `0` | success, including nothing to report |
| `1` | generic failure |
| `2` | usage: bad flags, bad id, page cap, request budget, cancelled prompt |
| `3` | auth: no session, rejected session, or an mtop token error twice |
| `4` | not found: item, seller |
| `5` | blocked: any risk-control refusal, or any request during the cooldown |
| `6` | network or timeout |
| `7` | api changed: a known endpoint, an unexpected shape |
| `130` | interrupted |

branch on `0`, retry `6`, and stop on the rest. never retry a `5`: the cli has
already paused every request to goofish for hours, and a retry fails at once.

```bash
xianyu search iphone --limit 3 > out.json
case $? in
  0) jq -r '.items[].title' out.json ;;
  5) echo "blocked; see: xianyu cooldown" >&2 ;;
  6) echo "network; retry later" >&2 ;;
  *) echo "search failed" >&2 ;;
esac
```
