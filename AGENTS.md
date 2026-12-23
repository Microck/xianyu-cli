# xianyu-cli

Terminal reader for the Xianyu / Goofish marketplace: search and inspect
listings with your own account, against Goofish's unofficial mtop gateway.

Docs: `README.md` is the front door, `docs/README.md` indexes the guides, and
`docs/cli-spec.md` is the interface contract (flags, exit codes, endpoints).
When a command or flag changes, update `docs/cli-spec.md` and
`docs/commands.md` in the same change. `docs-site/` is the published site at
xianyu.micr.dev: `content/docs/*.mdx` carries the same prose, and
`scripts/gen-reference.mjs` generates its flag tables from the binary, so a
stale table there is a build failure rather than a doc bug. `images/demos/*.gif`
is the single copy of the README clips; the site's `public/demos/` and the logo
files it serves are copied from the repo at build time by
`docs-site/scripts/sync-assets.mjs`, so never edit those copies by hand.

## Language

### Marketplace

**Item**: one listing, identified by its numeric goofish id. Item URLs
(`/item?id=...`) resolve to that id.
_Avoid_: product, ad, post

**Seller**: the account that posted an Item, identified by its numeric `userId`
(Goofish does not use "member"). The CLI noun is `user`.
_Avoid_: member, vendor

**Search**: a keyword plus optional filters (price range, personal sellers,
free shipping, publish age, sort order), run against
`mtop.taobao.idlemtopsearch.pc.search`.
_Avoid_: query (that is only the keyword)

**Favourite**: an Item the account has hearted on Goofish, listed by
`me favorites`.

### Protocol

**mtop**: Goofish's gateway protocol: `POST /h5/<api>/<version>/`, the JSON
payload in a `data` form field, and an MD5 `sign` over `token&t&appKey&data`.
_Avoid_: API call, request (both too generic here)

**Sign**: that MD5. It is computed in the CLI, never in the session engine,
because the engine hands back the Cookie header instead of a token.
_Avoid_: hash, signature header

**Token**: the `_m_h5_tk` cookie up to its first underscore. Rotates on expiry
and on some answers; one transparent retry covers it.
_Avoid_: auth token, session token

**Session**: the cookies that let the CLI act as a Profile's account, held only
by the session engine.
_Avoid_: credentials, login

**Block**: any risk-control refusal (`RGV587_ERROR`, `FAIL_SYS_USER_VALIDATE`,
`FAIL_SYS_ILLEGAL_ACCESS`, `FAIL_SYS_TRAFFIC_LIMIT`). Exit 5, recorded into the
shared cooldown, never retried.
_Avoid_: rate limit (that is one cause), ban

**Cooldown**: the shared pause every process honours after a Block.
_Avoid_: backoff, delay

### Account

**Profile**: one named account known to the CLI, with its Session. One Profile
is the default.
_Avoid_: account (ambiguous with the Goofish account), user

**Session engine**: Galleton, one background program per OS user, shared with
other tools. The release is pinned in `internal/cli/galleton.json` and its
client downloads, starts and restarts it. It keeps every Session in an encrypted
vault, attaches its cookies to each request, and keeps whatever Goofish sets in
return. All of this CLI's use of it is in `internal/cli/galleton.go`.
_Avoid_: daemon (fine in code), vault, cookie store

**Query**: always the `unb` cookie, the numeric account id.

## Invariants

- A cookie value never reaches `credentials.toml`, `config.toml`, stdout or a
  log line. `--debug` redacts every value of 16 bytes or more.
- The sign covers the exact JSON bytes sent in `data`; nothing re-encodes it
  between signing and the wire.
- `protected_cookies` in the adapter always contains `cookie2`, `unb`,
  `sgcookie` and `_tb_token_`. A renewal otherwise deletes the session.
- The adapter never sets `require_set_cookie`, and never sends a browser
  `User-Agent` (Goofish answers one with a `Partitioned` cookie Galleton
  does not support).
- The adapter carries the `proxy`, which Galleton stores encrypted. Only
  `auth login` (when no other Profile is logged in), `auth refresh` and
  `config set proxy` may move saved Sessions to another proxy; any other command
  that finds a different one stops. The same holds for the move of a login that
  xianyu-cli 0.2.0 saved.
- The Session engine is shared. Never shut it down, and never remove its OS
  service except in `auth service disable`.
- Only a command that needs a Session may download the engine. `--help`, guest
  browsing, `auth status`, `auth logout` and `cooldown` never do.
- One cooldown, one provider: every Block path (mtop JSON, HTTP/HTML, the
  engine's scheduled renewal) records the shared cooldown and pauses the
  engine's `goofish` provider. A request is admitted locally before any engine
  RPC that can renew.
- No retry on a Block. One retry on a token error. No retry on an expired
  session.
- Two hosts outside Goofish, neither ever sent a Goofish cookie, put through the
  session engine or the gate, and neither counted against the request budget.
  `api.frankfurter.dev` is fetched over plain HTTP with no session, no cookie and
  no key. CNY means no call at all, and its failure is an error or a dated
  fallback, never a silently unconverted price. A share link's shortener is
  followed once, and only when `xianyu agent` is given one, to read the item id
  out of the redirect.
