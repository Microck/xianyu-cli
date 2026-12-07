# troubleshooting

start with `xianyu doctor`: it prints one line per check and names the one that
failed. errors carry an exit code, and `--error-format json` turns the code and
category into a shape a script can branch on.

```bash
xianyu doctor
xianyu --error-format json doctor
```

## "profile ... has no session" (exit 3)

nothing is stored for the active profile. run `xianyu auth login`, or pass the
profile that has a session:

```bash
xianyu profile list
xianyu auth login --profile alt
```

## the session was rejected (exit 3)

goofish refused the stored cookies. try a renewal first, then a fresh login:

```bash
xianyu auth refresh
xianyu auth login
```

`FAIL_SYS_SESSION_EXPIRED` means the login is gone and only a new `auth login`
helps. an mtop token error (`FAIL_SYS_TOKEN_EMPTY`, `FAIL_SYS_TOKEN_EXPIRED`)
gets exactly one transparent retry before it is exit `3`, so seeing the code at
all means the retry also failed.

## blocked (exit 5)

see [staying-unblocked.md](staying-unblocked.md). the short version: do not
retry, wait out the cooldown, and clear any check in your normal browser.

if `doctor` exits `5` at the cooldown check and never reaches the gateway, that
is working as designed: the cooldown skips the network checks because sending
them is what it forbids.

## network (exit 6)

goofish or the rate host did not answer, or a proxy refused the connection. the
cli never falls back to a direct connection when a proxy is configured. check
the proxy first:

```bash
xianyu config get proxy
env | grep XIANYU_PROXY
xianyu doctor
```

a converted price is never printed from a rate the cli could not get: no cache
and a failed fetch is exit `6`, not a yuan price dressed as euros.

## api changed (exit 7)

goofish answered a known endpoint with a shape the cli does not understand, or
something answered with an html page in goofish's place. the error carries a
prefilled issue link with the endpoint, the http status and a redacted body
excerpt, and never an argument value, so filing it is one click.

an html page without a risk-control marker is reported as a network failure,
not a block: a proxy error page and a captive portal both look like that, and
treating one as a block would start a three hour cooldown for nothing.

## the qr code does not draw

the terminal cannot draw half-block characters, or the locale is not utf-8. the
cli prints the raw url under the code either way, so open that url on the phone
or type it in. `--timeout` bounds the wait.

## the login expires every few commands

the engine renews the token while commands run and stops ten seconds after the
last one exits. to keep it renewing between commands:

```bash
xianyu auth service enable    # linux with systemd
xianyu auth service status
```

`auth service run` does the same in the foreground for a container or another
supervisor.

## "config.toml is world-readable" when setting a proxy

a proxy with credentials must not be written to `config.toml`. pass it in the
environment instead:

```bash
export XIANYU_PROXY="socks5h://user:pass@127.0.0.1:1080"
```

## the fetch rate fails

the rate comes from `api.frankfurter.dev` over plain http. if it is blocked, a
cached table is used and the staleness is announced; with no cache the command
is exit `6`. set `currency` back to `CNY` to skip the call entirely.

## where the logs are

`--debug` writes one line per request and response to stderr. cookie values of
16 bytes or more are redacted, and error bodies are trimmed, so a debug log
never carries a credential.
