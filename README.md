<p align="center">
  <img src=".github/assets/xianyu-cli-logo.png" width="720" alt="xianyu cli logo">
</p>

<p align="center">
  <a href="https://github.com/Microck/xianyu-cli/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/Microck/xianyu-cli/ci.yml?branch=main&style=flat-square&label=ci&color=000000" alt="ci badge"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-mit-000000?style=flat-square" alt="license badge"></a>
</p>

---

`xianyu` is a terminal cli for xianyu (闲鱼, goofish) that lets you search the catalog with the filters the app has, open a listing down to its spec lines and its seller, and read your own profile, listings and favorites, all from your own account. it compiles to one self-contained Go binary with the session engine embedded, so the machine that runs it needs no Go toolchain. output is json by default, so everything pipes into `jq`. `--format pretty` is for humans.

[documentation](docs/README.md) | [command reference](docs/commands.md) | [github](https://github.com/Microck/xianyu-cli)

## why

if you already use xianyu and want it in the terminal, this cli gives you a practical path without the browser or the phone. search once, keep the results as json, and read a listing's price, spec lines, description, photos and seller from one command. prices are in yuan, and `--currency` adds your own currency next to every one of them. output is json by default, so scripts, agents and shell pipelines all read the same thing.

## install

the documented install path is a build from source, because the release build embeds the pinned session engine:

```bash
git clone https://github.com/Microck/xianyu-cli && cd xianyu-cli
make build     # bin/xianyu, engine embedded
```

```bash
make install   # the same binary into $GOBIN
```

building needs Go 1.25 or newer (`go.mod`), and `make build` downloads the pinned engine module once to compile it.

`go install github.com/Microck/xianyu-cli/cmd/xianyu@latest` also works, but a plain `go install` cannot run the bundle generator: that binary carries no engine bytes and builds the engine with its own Go toolchain on first login. it needs Go and module download access on the machine that logs in, once.

check that the install works:

```bash
xianyu --version
xianyu doctor
```

`doctor` checks that the config loads, the proxy setting parses, no cooldown is running, the mtop gateway answers one signed call, and the stored session works and names the account.

## quick start

```bash
xianyu auth login
xianyu search "iphone 15" --price-to 3000 --order newest --format pretty
xianyu item https://www.goofish.com/item?id=1082899415753 --format pretty
xianyu user items SELLER_ID --limit 5 --format pretty
xianyu me favorites --format pretty
```

piped, the same search is one json document:

```bash
xianyu search "机械键盘" --price-to 500 | jq -r '.items[] | "\(.price) \(.title)"'
```

## login

xianyu logs in with a qr code. the cli draws it in the terminal; scan it with the xianyu app and confirm on the phone:

```bash
xianyu auth login
```

the flow runs over plain HTTP against `passport.goofish.com`, so there is no browser, no captcha and no password anywhere. the raw url is printed too, in case the terminal cannot draw the code.

if you already use xianyu in a browser, importing that session is faster:

```bash
xianyu auth login --cookies ~/Downloads/www.goofish.com_cookies.txt
cat cookies.txt | xianyu auth login --cookies-stdin
```

netscape `cookies.txt`, a cookie-editor or editthiscookie json export, and a bare `Cookie:` header all work. a whole-browser export is fine: only `goofish.com` and `taobao.com` cookies are kept.

either way the cookies go into the bundled [galleton](https://github.com/Microck/galleton) session engine's encrypted vault, never into `credentials.toml`. the engine attaches them to every request and keeps the rotating `_m_h5_tk` mtop token.

```bash
xianyu auth status          # what is stored, offline
xianyu auth status --check  # prove the session with a real call
xianyu auth refresh         # rotate the mtop token now
xianyu auth logout
```

every command that reads goofish needs a session, search included: goofish refuses signed guest searches from datacenter addresses and returns little for guests in general.

run several accounts side by side with profiles:

```bash
xianyu auth login --cookies alt.txt --profile alt
xianyu profile list
xianyu profile use alt
xianyu search "iphone 15" --profile alt
```

details, including how the engine renews and where the files live: [docs/authentication.md](docs/authentication.md).

## commands

| command | what it does |
|---|---|
| `search [text...]` | keyword search with the filters the app has: `--price-from`/`--price-to` (yuan), `--order relevance\|newest\|price_low_to_high\|price_high_to_low`, `--personal`, `--free-shipping`, `--days`, `--page`, `--pages` (max 5), `--limit` |
| `item ID` | one listing's detail: price of record, original price, structured spec lines, description, photos, location and seller; the id is a bare number or a `www.goofish.com/item?id=...` url; `--seller` adds the seller block to pretty output |
| `user show ID` | a seller's public profile |
| `user items ID` | a seller's live listings; `--page` (from 1), `--limit` (the page size, 1..50) |
| `me show` | your profile |
| `me listings` | your own listings; `--page`, `--limit` |
| `me favorites` | items you favorited; `--page`, `--limit` |
| `auth login / status / refresh / logout` | import a session by qr code or cookies, inspect it, renew the token, or forget it |
| `auth service run / enable / disable / status / stop` | optional unattended renewal of the stored session |
| `profile list / use / remove` | several accounts side by side |
| `config path / list / get / set` | `config.toml`: `default_profile`, `request_interval`, `proxy`, `currency` |
| `doctor` | config, proxy, cooldown, gateway and session |
| `cooldown` / `cooldown clear` | show or lift the shared pause after a block |
| `mcp` / `mcp install` | serve the read commands to an agent harness over MCP |
| `completion bash\|zsh\|fish\|powershell` | shell completion |

global flags: `--profile`, `--format json|jsonl|pretty|toon`, `--no-color`, `--error-format text|json`, `--no-input`, `--debug`, `--currency CODE`.

every command and flag: [docs/commands.md](docs/commands.md).

## output formats

json is the default and there is no `--json` flag. `--format pretty` prints a table for reading, `--format jsonl` streams one item per line for list commands, and `--format toon` compacts the same fields for model context.

```bash
xianyu search "机械键盘" | jq '.items[0]'
xianyu search "机械键盘" --format jsonl | while read -r line; do echo "$line" | jq -r .id; done
```

exit codes are stable and worth branching on:

| code | meaning |
|---|---|
| 0 | success, including "nothing changed" |
| 1 | generic failure |
| 2 | usage: bad flags, bad id, page cap, request budget, cancelled prompt |
| 3 | auth: no session, session rejected, or an mtop token error twice |
| 4 | not found: item, seller |
| 5 | blocked: anti-bot (`RGV587`), a slider, illegal access, a rate limit, or any request during the cooldown that follows; never retried |
| 6 | network or timeout |
| 7 | api changed: a known endpoint returned an unexpected shape |
| 130 | interrupted |

`--error-format json` prints one envelope on stderr with `code`, `category`, `retryable`, `message`, `http_status`, `endpoint` and `suggested_commands`, and for an api change a prefilled issue url.

the full shape of a listing, and what each field comes from: [docs/output.md](docs/output.md).

## currency

prices are in yuan. `--currency EUR` (or `xianyu config set currency EUR`) adds a converted amount next to every yuan price and leaves the yuan fields exactly as they were:

```console
$ xianyu search iphone --limit 2 --currency EUR --format pretty
ID             PRICE            PLACE  SPEC                      TITLE
1082899415753  ¥3199 (€443.99)  山东   几乎全新 · 256GB · Apple/苹果  ...
prices in EUR at 1 CNY = 0.13879 EUR (2026-12-04)
```

in json the converted amount is `price_converted: {amount, currency}` (and `original_price_converted` for an original price) on each row, plus one `rate: {currency, rate, date, source}` block for the response. `source` is `fresh`, `cache` or `stale_cache`.

rates are the european central bank's reference rates, served keyless by [frankfurter](https://api.frankfurter.dev) over plain HTTP. that is the only host the cli contacts that is not goofish, and it never goes through the session engine. one table is cached under the state dir for 12 hours, so a day's commands cost one request. if the fetch fails and a cached table exists, the cli uses it and says so on stderr; with no cache at all the command fails rather than show a yuan price as if it were euros. amounts are rounded to the currency's own precision: two decimals, or a whole number for JPY, KRW, ISK, VND and CLP.

more: [docs/currency.md](docs/currency.md).

## agents

`xianyu mcp` serves read-only tools over MCP on stdin/stdout. each tool is the matching command line, so the tool output is the json the command prints and cannot drift from it.

```bash
xianyu mcp install claude-code   # ~/.claude.json
xianyu mcp install codex         # ~/.codex/config.toml
xianyu mcp install cursor        # ~/.cursor/mcp.json
```

tools: `search`, `item_show`, `user_show`, `user_items`, `me_show`, `me_listings`, `me_favorites`, `auth_status`. the five price tools take an optional `currency`. logging in and changing the account reach a person or a credential, so they are withheld and say so when an agent asks for one.

## staying unblocked

this is the real constraint, not the protocol. goofish's baxia layer refuses requests by ip reputation and by session behaviour, and it refuses datacenter addresses almost immediately.

- **one request every 2 seconds, shared by every process.** all `xianyu` processes and profiles on the machine queue behind one small state file, with up to 1s of random jitter on every gap. raise it with `xianyu config set request_interval 5s`; the floor is 350ms.
- **a block stops everything.** `RGV587`, a slider, illegal access or a rate limit ends the command with exit `5`, is never retried, and starts a shared three hour cooldown. until it ends every command fails at once with the time left and sends nothing, and the session engine is paused for as long.
- **small requests only.** `search` fetches at most 5 pages per command, and one command may send at most 40 requests.
- **no captcha solving.** if goofish wants a slider, open the site in your normal browser and clear it there, then import fresh cookies.

`xianyu cooldown` shows the pause, `xianyu doctor` and `xianyu auth status` too, and `xianyu cooldown clear` lifts it early. only clear it once goofish works normally in your browser.

keep the cli on the network you browse xianyu from, one account per ip. details: [docs/staying-unblocked.md](docs/staying-unblocked.md).

## out of scope

password and sms login, captcha solving, publishing or editing listings, chat, and a watch engine. each is either a credential-handling problem, a captcha problem, or a write path whose failure mode is worse than its absence. the cli is a reader with a login.

## license

[mit](LICENSE)
