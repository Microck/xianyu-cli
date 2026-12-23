# Authentication

goofish has no password API worth using, and its web login is a QR code the
phone approves. The CLI supports that flow directly, and a cookie import from a
browser session. Either way the cookies end up in
[galleton](https://github.com/Microck/galleton), the session engine, and the CLI
itself never keeps one.

## QR login

```bash
xianyu auth login
```

The CLI asks `passport.goofish.com` for a login QR code, draws it in the
terminal with half-block characters, and polls until the code changes state. It
also prints the raw URL, for a terminal that cannot draw the code.

Scan it with the xianyu app and confirm on the phone. The phone authorises the
desktop, so there is no browser, no captcha and no password anywhere.

| status | what was drawn | what happens next |
|---|---|---|
| `NEW` | a fresh code | waiting for the scan |
| `SCANED` | the same code, now scanned | waiting for the confirm on the phone |
| `CONFIRMED` | - | the cli exchanges the code for cookies and stores the session |
| `EXPIRED` | the same code, expired | one replacement is drawn; a second expiry, or one after `--timeout`, is exit `3` |
| `CANCELED` | - | the login was cancelled on the phone |

`--timeout` bounds the whole flow (default `3m`). `--no-input` never prompts.

## Cookie import

If you already use xianyu in a browser, an export is faster:

```bash
xianyu auth login --cookies ~/Downloads/www.goofish.com_cookies.txt
cat cookies.txt | xianyu auth login --cookies-stdin
cat cookies.txt | xianyu auth login --cookies-stdin --domain goofish.com
```

Read formats: netscape `cookies.txt`, cookie-editor and edithiscookie JSON
exports, and a bare `Cookie: name=value; name=value` header. A whole-browser
export is fine: only `goofish.com` and `taobao.com` cookies are kept.

`--domain` accepts cookies from one extra host; the cookies keep their own
domains, and the default is `www.goofish.com`.

After a successful login the CLI offers to keep the session renewed in the
background:

```text
Keep the session renewed in the background? [y/N]
```

`y` runs `xianyu auth service enable` for you. `--service` and `--no-service`
answer without asking, and `--no-input`, a non-terminal and an already
configured service all skip the question.

## The session engine

The cookies go into galleton's encrypted vault at
`$XDG_CONFIG_HOME/galleton/` (directory `0700`, files `0600`), never into
`credentials.toml`. The engine attaches them to every account request and keeps
whatever goofish sets in return.

- **The mtop token rotates constantly.** `_m_h5_tk` is the mtop session token,
  and the engine renews it through the guest-safe home feed call every five
  minutes while it runs. A command also reads the cookie header back after each
  call, so it signs with the current token.
- **Four cookies are protected.** `cookie2`, `unb`, `sgcookie` and `_tb_token_`
  cannot be replaced by ordinary replies. A successful renewal can update
  or delete them. The CLI checks for the required session cookie before
  using the account and after a manual refresh.
- **The engine starts and stops by itself.** The first login downloads it once
  and checks its checksum. It starts with the first command that needs the
  account and stops ten minutes after the last use. Every command rotates the
  token on its own, so unattended renewal is optional.
- **One engine serves every tool.** Other programs of yours that use Galleton
  share it and its vault. Each one keeps its own sessions.

The login itself is import-then-validate: the CLI imports the cookies into a
new engine session, reads the account through it, and only then repoints
`credentials.toml` at the new session and deletes the replaced one. A rejected
import is removed from the vault and the previous session stays.

## Session commands

```bash
xianyu auth status          # local metadata; works offline
xianyu auth status --check  # ask the engine and goofish; check the account identity
xianyu auth refresh         # renew the mtop token now
xianyu auth logout          # forget this profile's session, keep its config
```

`auth status` shows local profile information. Add `--check` to see the
engine state and test the account. Read `session_valid` for the outcome.
If the check is inconclusive, the CLI omits that field, keeps `logged_in`
at its local value and reports `check_error` and `reason`.

`auth refresh` rotates the mtop token. A successful refresh alone cannot
confirm the account identity. If the engine reports `renewal_uncertain`,
it has paused automatic renewal. Check `auth status --check` before taking
further action.

## Keep it renewed between commands

```bash
xianyu auth service enable    # keep the engine running from login on
xianyu auth service status
xianyu auth service disable
```

`enable` adds a systemd user unit on Linux, a launch agent on macOS or a
scheduled task on Windows. The service is shared, so `disable` also ends
background renewal for other tools that use Galleton. Saved logins stay.

## Profiles

Each account gets its own session and its own config entry:

```bash
xianyu auth login --profile alt
xianyu profile list
xianyu profile use alt
xianyu search "iphone 15" --profile alt
xianyu profile remove alt --yes
```

`--profile` beats the config's `default_profile`, which beats `default`.
`XIANYU_PROFILE` sets the same value from the environment.

`profile remove` deletes the session and the config entry; `auth logout` only
forgets the session.

## The login flow, in detail

For the curious and for anyone adapting this:

1. `passport.goofish.com` serves the login page and sets `cookie2`, `cna` and a
   csrf token. The flow keeps its own cookie jar, separate from the account's
   stored session.
2. A generate call returns the QR code content and a key. The CLI draws it.
3. Polling reports `NEW`, `SCANED` or `CONFIRMED`. `CONFIRMED` returns a
   one-time token.
4. The token is exchanged for the session cookies. The exchange sets `unb`
   and the rest of the login cookies.
5. One further mtop call with those cookies runs so the gateway issues a
   logged-in `_m_h5_tk`; the call itself is expected to fail unsigned, and only
   its `Set-Cookie` matters.
6. The cookies and a validating `me` call go to the engine. On success the
   profile's session id is updated.

The flow runs over plain HTTP with the same browser headers the QR page is
loaded with, and it is paced by the same gate as every other request. The login
cookies never travel through the account's stored session: the flow keeps its
own cookie jar and hands the result to the engine only at the end.

One deliberate exception sits in the engine's adapter: it sends no browser
`user-agent` on its own renewals. goofish answers a browser identity there with
`mtop_partitioned_detect=1; Partitioned`, which galleton `0.1.x` treats as a
fatal protocol error and then deletes the session over. A plain Go identity
gets the same rotation without that cookie, and the user agent does not move
the `RGV587` verdict either way.
