# staying unblocked

this is the real constraint, not the protocol. goofish sits behind baxia, a
risk layer that decides by ip reputation and by session behaviour. it refuses
datacenter and vps addresses almost immediately, and it refuses a session that
asks for too much. a refused request can take the browser login down with it.

the cli is built to stay well under that line, and none of the limits below has
a flag to turn off.

## pacing shared by every process

at most one request every 2 seconds goes to goofish, plus up to 1 second of
random jitter on every gap. every `xianyu` process, profile and mcp server on
the machine queues behind the same slot through a small state file written
under a file lock:

```
$XDG_STATE_HOME/xianyu-cli/throttle.json
```

raise the gap if you like; the floor is 350 ms:

```bash
xianyu config set request_interval 5s
```

the session engine keeps the same interval between its own renewals, so a
command plus a renewal cannot burst either.

## a block stops everything

`RGV587_ERROR`, a slider (`FAIL_SYS_USER_VALIDATE`), an illegal-access refusal
or a rate limit ends the command with exit `5`. it is never retried: every
retry extends the block.

the block starts a **three hour cooldown**, shared by every process and
profile. until it ends, every command fails at once with the time left and
sends nothing, and the session engine is paused for as long too, so it sends no
token renewal while goofish is blocking you. the pause survives an engine
restart.

```bash
xianyu cooldown              # blocked since, until, time left, cause, interval
xianyu doctor                # shows it and skips its network checks
xianyu auth status           # has a cooldown field while it lasts
xianyu cooldown clear --yes  # lift it early
```

clearing early sends requests while goofish is still likely to refuse them,
which extends the block. clear it only once goofish works normally in your
browser.

## small requests

| limit | value |
|---|---|
| `search --pages` | at most 5 pages per command |
| one command, one mcp tool call | at most 40 requests |
| page size on the list commands | at most 50 rows |
| request interval | 2 seconds by default, floor 350 ms |

## no captcha solving

the cli never automates a slider or a captcha. if goofish asks for one, open
`www.goofish.com` in your normal browser and clear it there, then export fresh
cookies and run `xianyu auth login` again.

## what you should do

- keep intervals generous. a handful of commands every few minutes is fine;
  a loop is not.
- run the cli from the same network you browse xianyu from. datacenter, vps and
  commercial vpn ip ranges are flagged far faster than a home connection.
- one account per ip. several accounts behind one address is exactly the
  pattern the risk layer watches for.
- if you need a proxy, set `proxy` in `config.toml` or `XIANYU_PROXY`
  (`socks5h://127.0.0.1:1080`, `http://host:port`). all goofish traffic then
  goes through it, the engine's renewals included, and if it is unreachable the
  request fails with exit `6` rather than falling back to a direct connection.
  a running engine keeps the proxy it started with, and a command configured
  with a different one refuses to attach. `config.toml` is world-readable, so a
  proxy with credentials goes in `XIANYU_PROXY` only.
- when you hit a block: stop, wait out the cooldown, open xianyu in your normal
  browser and clear any check there. if the session stays blocked, export fresh
  cookies and log in again.

none of this makes automated use invisible. goofish can still block the
session; the cli only makes it much less likely and stops making it worse when
it happens.
