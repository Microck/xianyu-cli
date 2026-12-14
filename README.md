<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/xianyu-cli-logo-dark.svg">
    <img src=".github/assets/xianyu-cli-logo-light.svg" width="720" alt="xianyu cli logo">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/Microck/xianyu-cli/releases"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/release/Microck/xianyu-cli.svg?variant=secondary&amp;size=xs&amp;logo=false&amp;mode=dark"><img src="https://shieldcn.dev/github/release/Microck/xianyu-cli.svg?variant=secondary&amp;size=xs&amp;logo=false&amp;mode=light" alt="release"></picture></a>
  <a href="https://www.npmjs.com/package/@microck/xianyu-cli"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/npm/dt/%40microck%2Fxianyu-cli.svg?variant=secondary&amp;size=xs&amp;logo=false&amp;mode=dark"><img src="https://shieldcn.dev/npm/dt/%40microck%2Fxianyu-cli.svg?variant=secondary&amp;size=xs&amp;logo=false&amp;mode=light" alt="npm total downloads"></picture></a>
  <a href="https://github.com/Microck/xianyu-cli/actions/workflows/ci.yml"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/ci/Microck/xianyu-cli.svg?workflow=ci.yml&amp;branch=main&amp;variant=secondary&amp;size=xs&amp;logo=false&amp;mode=dark"><img src="https://shieldcn.dev/github/ci/Microck/xianyu-cli.svg?workflow=ci.yml&amp;branch=main&amp;variant=secondary&amp;size=xs&amp;logo=false&amp;mode=light" alt="ci status"></picture></a>
  <a href="LICENSE"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/license/Microck/xianyu-cli.svg?variant=secondary&amp;size=xs&amp;logo=false&amp;mode=dark"><img src="https://shieldcn.dev/github/license/Microck/xianyu-cli.svg?variant=secondary&amp;size=xs&amp;logo=false&amp;mode=light" alt="license"></picture></a>
</p>

---

`xianyu` is a terminal cli for xianyu (闲鱼, goofish) that lets you search the catalog with the filters the app has, open a listing down to its spec lines and its seller, and read your own profile, listings and favorites, all from your own account. it compiles to one self-contained Go binary with the session engine embedded, so the machine that runs it needs no Go toolchain. output is json by default, so everything pipes into `jq`. `--format pretty` is for humans.

[documentation](https://xianyu.micr.dev/docs) | [command demos](https://xianyu.micr.dev/docs/examples) | [npm](https://www.npmjs.com/package/@microck/xianyu-cli) | [github](https://github.com/Microck/xianyu-cli)

![search demo](images/demos/search.gif)

## why

if you already use xianyu and want it in the terminal, this cli gives you a practical path without the browser or the phone. search once, keep the results as json, and read a listing's price, spec lines, description, photos and seller from one command. prices are in yuan, and `--currency` adds your own currency next to every one of them. output is json by default, so scripts, agents and shell pipelines all read the same thing.

## install

### linux or macos

install the binary with curl:

```bash
curl -fsSL https://xianyu.micr.dev/install.sh | sh
xianyu --version
```

the installer places `xianyu` in `~/.local/bin` (override with `XIANYU_INSTALL_DIR`).

### windows

install via scoop:

```powershell
scoop bucket add microck https://github.com/Microck/scoop-bucket
scoop install microck/xianyu
xianyu --version
```

### using a package manager

```bash
# homebrew
brew install Microck/tap/xianyu

# npm
npm i -g @microck/xianyu-cli

# arch linux (aur)
yay -S xianyu-cli-bin
```

the homebrew tap ships a cask, and the cask clears the quarantine flag after install because the binary is not notarized by apple. the npm package is `@microck/xianyu-cli`; the command it installs is `xianyu`. the package runs no install scripts: the binary ships in a platform package such as `@microck/xianyu-cli-linux-x64`, npm installs only the one for your os and cpu, and the wrapper runs it. so the plain command works on npm 12 and with ignore-scripts=true.

### go install

```bash
go install github.com/Microck/xianyu-cli/cmd/xianyu@latest
xianyu --version
```

a plain `go install` cannot run the bundle generator, so that binary carries no engine bytes and builds the engine with its own Go toolchain on first login. it needs Go and module download access on the machine that logs in, once.

### release archives

every release carries `xianyu_<version>_<os>_<arch>.tar.gz` (`.zip` on windows) for linux, macos and windows on amd64 and arm64, next to `checksums.txt` with a github provenance attestation:

```sh
gh release download --repo Microck/xianyu-cli --pattern checksums.txt
gh attestation verify checksums.txt --repo Microck/xianyu-cli
```

### build from source

```bash
git clone https://github.com/Microck/xianyu-cli && cd xianyu-cli
make build     # bin/xianyu, engine embedded
```

```bash
make install   # the same binary into $GOBIN
```

building needs Go 1.25 or newer (`go.mod`), and `make build` downloads the pinned engine module once to compile it.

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

the filters are the app's own: `--region`, `--new`, `--free-shipping`, `--days`, `--order` and the rest, and `--currency` converts every price it prints. an `item` run also reports the delivery fee, the quantity, the inspection badge and the video.

```bash
xianyu search 机械键盘 --region 广东 --new --free-shipping --days 7 --order credit --format pretty
xianyu item 1082899415753 | jq '{shipping_fee, quantity, appraised, video: .video.play_url}'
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
xianyu auth status --check  # check the account identity
xianyu auth refresh         # rotate the mtop token now
xianyu auth logout
```

if a check can't tell whether the session works, it leaves out `session_valid` and reports a `reason`. [check the reason](docs/troubleshooting.md#authentication-failed-exit-3) before asking for a new qr code.

to browse without signing in, install chrome or chromium and run:

```bash
xianyu search "Alpha M65" --guest --limit 5 --format pretty
xianyu item 1105114618463 --guest
```

`--guest` sends your keyword to hubbuy or your item id to fishgoo in a temporary browser profile. search reads the first batch. filters and seller details need a signed-in profile. [how it works](docs/agents.md#guest-browsing).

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
| `search [text...]` | keyword search with the filters the app has: `--price-from`/`--price-to` (yuan), `--order relevance\|newest\|price_low_to_high\|price_high_to_low\|price_drop\|credit`, the site's checkbox filters (`--personal`, `--appraised`, `--free-shipping`, `--new`, `--curated`, `--good-shop`, `--resell`), `--days`, `--region PROVINCE[/CITY[/AREA]]`, `--page`, `--pages` (max 5), `--limit` |
| `item ID` | one listing's detail: price of record, original price, structured spec lines, description, photos, location, delivery fee and quantity, the listing's video, the inspection badge and the seller; the id is a bare number or a `www.goofish.com/item?id=...` url; `--seller` adds the seller block to pretty output; `--agent superbuy,acbuy` adds buy links |
| `user show ID` | a seller's public profile |
| `user items ID` | a seller's live listings; `--page` (from 1), `--limit` (the page size, 1..50) |
| `me show` | your profile |
| `me listings` | your own listings; `--page`, `--limit` |
| `me favorites` | items you favorited; `--page`, `--limit` |
| `auth login / status / refresh / logout` | import a session by qr code or cookies, inspect it, renew the token, or forget it |
| `auth service run / enable / disable / status / stop` | optional unattended renewal of the stored session |
| `profile list / use / remove` | several accounts side by side |
| `config path / list / get / set` | `config.toml`: `default_profile`, `request_interval`, `proxy`, `currency`, `default_agent` |
| `doctor` | config, proxy, cooldown, gateway and session |
| `cooldown` / `cooldown clear` | show or lift the shared pause after a block |
| `mcp` / `mcp install` | serve the read commands to an agent harness over MCP |
| `agent ITEM` | shopping-agent links from a listing id or url, or `--reverse` to read one back; needs no session |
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
| 3 | authentication failed. check `reason` before asking for a new login |
| 4 | not found: item, seller |
| 5 | blocked: anti-bot (`RGV587`), a slider, illegal access, a rate limit, or any request during the cooldown that follows; never retried |
| 6 | network or timeout |
| 7 | api changed: a known endpoint returned an unexpected shape |
| 130 | interrupted |

`--error-format json` prints one envelope on stderr with `code`, `category`, `retryable` and `message`. it includes `reason`, `http_status`, `endpoint` and `suggested_commands` when available, and a prefilled issue url for an api change.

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

rates are the european central bank's reference rates, served keyless by [frankfurter](https://api.frankfurter.dev) over plain HTTP. it never goes through the session engine. the cli also follows a share link’s shortener when `xianyu agent` is given one. one table is cached under the state dir for 12 hours, so a day's commands cost one request. if the fetch fails and a cached table exists, the cli uses it and says so on stderr; with no cache at all the command fails rather than show a yuan price as if it were euros. amounts are rounded to the currency's own precision: two decimals, or a whole number for JPY, KRW, ISK, VND and CLP.

more: [docs/currency.md](docs/currency.md).

## mcp

`xianyu mcp` serves read-only tools over MCP on stdin/stdout. each tool is the matching command line, so the tool output is the json the command prints and cannot drift from it.

```bash
xianyu mcp install claude-code   # ~/.claude.json
xianyu mcp install codex         # ~/.codex/config.toml
xianyu mcp install cursor        # ~/.cursor/mcp.json
```

tools: `search`, `item_show`, `user_show`, `user_items`, `me_show`, `me_listings`, `me_favorites`, `auth_status`, `agent_link`. the five price tools take an optional `currency`, and `item_show` takes an optional `agent` for its buy links. logging in and changing the account reach a person or a credential, so they are withheld and say so when an agent asks for one.

## agent links

`xianyu agent` turns a listing into shopping-agent links, so an agent can buy the item for you, and reads an agent link back into the listing.

```bash
xianyu agent 1045171414271 --agent superbuy --format pretty
xianyu agent --reverse "https://www.acbuy.com/product?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"
xianyu config set default_agent kakobuy
```

it needs no login: the conversion is an id and a template. with no `--agent` it prints every agent, and an unverified row opens its note with `unverified:`. links carry no referral or affiliate code. an `m.tb.cn` share link is followed once, with no cookie, to learn the id it names.

the agent table is in [docs/agents.md](docs/agents.md).

## what it looks like

these recordings use public listings and the read-only commands. nothing is published, edited, messaged or favorited. the [command demo gallery](https://xianyu.micr.dev/docs/examples) has the same four clips next to the commands that produced them.

### search the catalog

`--format pretty` prints a table; the default json pipes straight into `jq`.

![search demo](images/demos/search.gif)

### filter a search

region, condition, price ceiling, sort order and a currency conversion in one command.

![filters demo](images/demos/filters.gif)

### inspect a listing

the price of record, the spec lines, the seller, and buy links for the shopping agents.

![item demo](images/demos/item.gif)

### hand a listing to a shopping agent

turn a goofish id or url into agent links, then read one back into the listing.

![agent demo](images/demos/agent.gif)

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

## documentation

full docs live at [xianyu.micr.dev/docs](https://xianyu.micr.dev/docs): install, the qr login walkthrough, the command reference generated from the binary, exit codes, currency and staying unblocked. the site source is in `docs-site`.

- [docs/cli-spec.md](docs/cli-spec.md): the interface contract and every endpoint the cli uses
- [docs/agents.md](docs/agents.md): the shopping-agent table
- [agents.md](AGENTS.md): vocabulary

## license

[mit](LICENSE)
