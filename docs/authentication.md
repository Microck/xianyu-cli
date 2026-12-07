# authentication

goofish has no password api worth using, and its web login is a qr code the
phone approves. the cli supports that flow directly, and a cookie import from a
browser session. either way the cookies end up in the bundled
[galleton](https://github.com/Microck/galleton) session engine, and the cli
itself never holds one.

## qr login

```bash
xianyu auth login
```

the cli asks `passport.goofish.com` for a login qr code, draws it in the
terminal with half-block characters, and polls until the code changes state. it
also prints the raw url, for a terminal that cannot draw the code.

scan it with the xianyu app and confirm on the phone. the phone authorises the
desktop, so there is no browser, no captcha and no password anywhere.

| status | what was drawn | what happens next |
|---|---|---|
| `NEW` | a fresh code | waiting for the scan |
| `SCANED` | the same code, now scanned | waiting for the confirm on the phone |
| `CONFIRMED` | - | the cli exchanges the code for cookies and stores the session |
| `EXPIRED` | the same code, expired | one replacement is drawn; a second expiry, or one after `--timeout`, is exit `3` |
| `CANCELED` | - | the login was cancelled on the phone |

`--timeout` bounds the whole flow (default `3m`). `--no-input` never prompts.

## cookie import

if you already use xianyu in a browser, an export is faster:

```bash
xianyu auth login --cookies ~/Downloads/www.goofish.com_cookies.txt
cat cookies.txt | xianyu auth login --cookies-stdin
cat cookies.txt | xianyu auth login --cookies-stdin --domain goofish.com
```

read formats: netscape `cookies.txt`, cookie-editor and edithiscookie json
exports, and a bare `Cookie: name=value; name=value` header. a whole-browser
export is fine: only `goofish.com` and `taobao.com` cookies are kept.

`--domain` accepts cookies from one extra host; the cookies keep their own
domains, and the default is `www.goofish.com`.

after a successful login the cli offers to keep the session renewed in the
background:

```text
Keep the session renewed in the background? [y/N]
```

`y` runs `xianyu auth service enable` for you. `--service` and `--no-service`
answer without asking, and `--no-input`, a non-terminal and an already
configured service all skip the question.

## the session engine

the cookies go into galleton's encrypted vault at
`$XDG_CONFIG_HOME/xianyu-cli/galleton/` (directory `0700`, files `0600`), never
into `credentials.toml`. the engine attaches them to every account request and
keeps whatever goofish sets in return.

- **the mtop token rotates constantly.** `_m_h5_tk` is the mtop session token,
  and the engine renews it through the guest-safe home feed call every five
  minutes while it runs. a command also reads the cookie header back after each
  call, so it signs with the current token.
- **four cookies are protected.** `cookie2`, `unb`, `sgcookie` and `_tb_token_`
  are never replaced by a renewal. the renewal endpoint answers with
  `cookie2=...; Max-Age=-1`, and without the protected list the engine would
  delete the real session on its first rotation.
- **the engine runs only while commands do.** it starts with the first command
  that needs the account, and stops ten seconds after the last one exits. every
  command rotates the token on its own, so unattended renewal is optional.

the login itself is import-then-validate: the cli imports the cookies into a
new engine session, reads the account through it, and only then repoints
`credentials.toml` at the new session and deletes the replaced one. a rejected
import is removed from the vault and the previous session stays.

## session commands

```bash
xianyu auth status          # local metadata; works offline
xianyu auth status --check  # ask the engine and goofish; proves the session
xianyu auth refresh         # renew the mtop token now
xianyu auth logout          # forget this profile's session, keep its config
```

`auth status` prints the profile, the account id and nick, the engine's state,
the last and next renewal, the cookie count, and the cooldown while one lasts.
`refresh` fails when goofish has revoked the login, and then only a new
`auth login` helps.

## keeping it renewed between commands

```bash
xianyu auth service run       # foreground, for a container or another supervisor
xianyu auth service enable    # a systemd user unit on linux, started at login
xianyu auth service status
xianyu auth service disable   # remove the unit
xianyu auth service stop      # stop an idle engine without deleting credentials
```

`enable` is linux-only: elsewhere it refuses and points at `service run`. the
unit carries the binary's absolute paths and `XIANYU_PROXY`, never a
credential.

## profiles

each account gets its own session and its own config entry:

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

## the login flow, in detail

for the curious and for anyone adapting this:

1. `passport.goofish.com` serves the login page and sets `cookie2`, `cna` and a
   csrf token. the flow keeps its own cookie jar, separate from the account's
   stored session.
2. a generate call returns the qr code content and a key. the cli draws it.
3. polling reports `NEW`, `SCANED` or `CONFIRMED`. `CONFIRMED` returns a
   one-time token.
4. the token is exchanged for the session cookies. the exchange sets `unb`
   and the rest of the login cookies.
5. one further mtop call with those cookies runs so the gateway issues a
   logged-in `_m_h5_tk`; the call itself is expected to fail unsigned, and only
   its `Set-Cookie` matters.
6. the cookies and a validating `me` call go to the engine. on success the
   profile's session id is updated.

the flow runs over plain HTTP with the same browser headers the qr page is
loaded with, and it is paced by the same gate as every other request. the login
cookies never travel through the account's stored session: the flow keeps its
own cookie jar and hands the result to the engine only at the end.

one deliberate exception sits in the engine's adapter: it sends no browser
`user-agent` on its own renewals. goofish answers a browser identity there with
`mtop_partitioned_detect=1; Partitioned`, which galleton `0.1.x` treats as a
fatal protocol error and then deletes the session over. a plain Go identity
gets the same rotation without that cookie, and the user agent does not move
the `RGV587` verdict either way.
