# Currency

goofish prices in yuan and nothing else. `--currency` adds a converted amount
next to every yuan price. It never replaces a yuan field, because the yuan
number is the price of record and the rate is a second opinion about it.

```bash
xianyu search iphone --limit 2 --currency EUR
xianyu config set currency EUR      # make it the default
xianyu config set currency CNY      # back to no conversion
```

`--currency` beats the config's `currency`, which beats `CNY`. `CNY` means no
conversion and no network call at all, so the default path stays free.

```console
$ xianyu search iphone --limit 2 --currency EUR --format pretty
ID             PRICE            PLACE  SPEC                      TITLE
1082899415753  ¥3199 (€443.99)  山东   几乎全新 · 256GB · Apple/苹果  ...
prices in EUR at 1 CNY = 0.13879 EUR (2026-12-04)
```

## JSON shape

Each row keeps its yuan fields and gains the converted ones:

```json
{
  "price": 3199,
  "currency": "CNY",
  "price_text": "¥3199",
  "price_converted": {"amount": 443.99, "currency": "EUR"}
}
```

An original price, when the listing has one, gains
`original_price_converted` in the same shape. The response carries one `rate`
block, never one per row, because the whole page shares one rate and one date:

```json
"rate": {"currency": "EUR", "rate": 0.13879, "date": "2026-12-04", "source": "cache"}
```

`rate` is how many units of the currency one yuan buys. `source` is one of:

| source | meaning |
|---|---|
| `fresh` | fetched just now |
| `cache` | a stored table still inside its 12 hour life |
| `stale_cache` | a stored table past its life, used because the fetch failed; the cli also says so on stderr |

## Where the rate comes from

The european central bank's daily reference rates, served keyless by
[frankfurter](https://api.frankfurter.dev) over plain HTTP at
`https://api.frankfurter.dev/v1/latest?base=CNY`.

That is one of two hosts the CLI contacts that are not goofish (the other is a
share link's shortener, followed only when `xianyu agent` is given one). It
takes a separate `net/http` client: it never goes through the session engine, is
never sent a goofish cookie, is never paced by the goofish gate, and does not
count against the per-command request budget.

## Caching and failure

| situation | what happens |
|---|---|
| no cache, fetch succeeds | table cached for 12 hours in `$XDG_STATE_HOME/xianyu-cli/rates.json` (mode `0600`), `source: fresh` |
| cache is younger than 12 hours | no network call at all, `source: cache` |
| cache is older, fetch succeeds | table refreshed, `source: fresh` |
| cache is older, fetch fails | the cached table is used, `source: stale_cache`, a notice on stderr names its date |
| no cache, fetch fails | exit `6`; the cli never prints a yuan price dressed as euros |
| the code is not three letters | exit `2` before any request |
| the code is well formed but the ecb does not publish it | exit `6`, with the list of codes the table does cover |

12 hours is deliberate: the ECB publishes once per working day, so a day's
commands cost one request.

One cache file per state directory serves every profile, which is correct: the
rate is a public fact, not an account's.

## Rounding

Amounts are rounded once, to the currency's own precision: two decimals, or a
whole number for `JPY`, `KRW`, `ISK`, `VND` and `CLP`. The conversion runs in
integer cents, so no float drift creeps in across a page of rows.

## Which commands honour it

Every command that prints a price: `search`, `item`, `user items`,
`me listings` and `me favorites`. The MCP tools for those five take an optional
`currency` argument, passed through as `--currency`.

## Currencies

`xianyu --currency` (and `config set currency`) accepts any code the ECB
publishes. A code that is not three letters is exit `2` before any request; a
well-formed code the table does not carry is exit `6`, with the list the table
does cover.
