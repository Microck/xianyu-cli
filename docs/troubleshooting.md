# Troubleshooting

Start with `xianyu doctor`: it prints one line per check and names the one that
failed. Errors carry an exit code, and `--error-format json` turns the code and
category into a shape a script can branch on.

```bash
xianyu doctor
xianyu --error-format json doctor
```

## "profile ... has no session" (exit 3)

Nothing is stored for the active profile. Run `xianyu auth login`, or pass the
profile that has a session:

```bash
xianyu profile list
xianyu auth login --profile alt
```

## Authentication failed (exit 3)

Use `--error-format json` and read `reason`. Run `xianyu auth login` for
`session_expired`, `reauth_required` or `session_missing` after checking the
selected profile. For `token_rejected`, the CLI already retried once.
Use `xianyu auth refresh` to request a new mtop token.

For `renewal_uncertain`, `engine_access` or `configuration_error`, check
`xianyu auth status --check`. A failed identity check or an HTTP refusal alone
cannot establish expiry.

## Blocked (exit 5)

See [staying-unblocked.md](staying-unblocked.md). The short version: do not
retry, wait out the cooldown, and clear any check in your normal browser.

If `doctor` exits `5` at the cooldown check and never reaches the gateway, that
is working as designed: the cooldown skips the network checks because sending
them is what it forbids.

## Network (exit 6)

goofish or the rate host did not answer, or a proxy refused the connection. The
CLI never falls back to a direct connection when a proxy is configured. Check
the proxy first:

```bash
xianyu config get proxy
env | grep XIANYU_PROXY
xianyu doctor
```

A converted price is never printed from a rate the CLI could not get: no cache
and a failed fetch is exit `6`, not a yuan price dressed as euros.

## API changed (exit 7)

goofish answered a known endpoint with a shape the CLI does not understand, or
something answered with an html page in goofish's place. The error carries a
prefilled issue link with the endpoint, the HTTP status and a redacted body
excerpt, and never an argument value, so filing it is one click.

An html page without a risk-control marker is reported as a network failure,
not a block: a proxy error page and a captive portal both look like that, and
treating one as a block would start a three hour cooldown for nothing.

## The QR code does not draw

The terminal cannot draw half-block characters, or the locale is not utf-8. The
CLI prints the raw URL under the code either way, so open that URL on the phone
or type it in. `--timeout` bounds the wait.

## The login expires every few commands

The engine renews the token while it runs and stops ten minutes after the last
use. To keep it renewing between commands:

```bash
xianyu auth service enable
xianyu auth service status
```

## "the saved login uses another proxy" (exit 2)

The proxy changed since the last login. Run `xianyu auth refresh` to move the
saved logins to the current one, or set the old proxy again.

## "config.toml is world-readable" when setting a proxy

A proxy with credentials must not be written to `config.toml`. Pass it in the
environment instead:

```bash
export XIANYU_PROXY="socks5h://user:pass@127.0.0.1:1080"
```

## The fetch rate fails

The rate comes from `api.frankfurter.dev` over plain HTTP. If it is blocked, a
cached table is used and the staleness is announced; with no cache the command
is exit `6`. Set `currency` back to `CNY` to skip the call entirely.

## Where the logs are

`--debug` writes one line per request and response to stderr. Cookie values of
16 bytes or more are redacted, and error bodies are trimmed, so a debug log
never carries a credential.
