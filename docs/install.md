# install

`xianyu` is one Go binary. The build embeds the pinned Galleton session engine,
so the machine that runs it needs no Go toolchain and no separate daemon
install.

## build from source

This is the documented install path, because only a build through the Makefile
runs the bundle generator:

```bash
git clone https://github.com/Microck/xianyu-cli && cd xianyu-cli
make build     # bin/xianyu
```

```bash
make install   # the same binary into $GOBIN
```

`make build` runs `go run ./cmd/bundle-galleton` first: it downloads the pinned
engine module, checks its checksums, compiles it for this OS and architecture,
and generates the payload the tagged build embeds. That step needs network
access to the Go module proxy once. Go 1.25 or newer is required (`go.mod`).

## go install

```bash
go install github.com/Microck/xianyu-cli/cmd/xianyu@latest
```

This works, but a plain `go install` cannot run the bundle generator, so that
binary carries no engine bytes. On its first logged-in use it builds the pinned
engine with the Go toolchain it was installed with, after checking the same
checksums. That means Go and module download access on the machine that logs
in, once. Prefer `make build` unless you are installing on a machine that
already has Go.

## check it works

```bash
xianyu --version
xianyu doctor
```

`doctor` runs five checks in order and prints one line each:

| check | what it proves |
|---|---|
| config | `config.toml` loaded, and where it is |
| proxy | the proxy setting parses, or none is set |
| cooldown | no cooldown is running; shows the request interval |
| gateway | the mtop gateway answers one signed call |
| session | the stored session works and names the account |

while a cooldown lasts, the gateway and session checks are skipped, because
sending them is what the cooldown forbids, and `doctor` exits `5`. Any other
failed check exits `1`.

## upgrading

there is no `update` command. Rebuild or reinstall with the same command you
used before; `xianyu --version` prints the build version.

## where things live

| path | holds |
|---|---|
| `$XDG_CONFIG_HOME/xianyu-cli/config.toml` | the four settings, world-readable, nothing secret |
| `$XDG_CONFIG_HOME/xianyu-cli/credentials.toml` | which engine session each profile uses, mode `0600` |
| `$XDG_CONFIG_HOME/xianyu-cli/galleton/` | the encrypted cookie vault and the engine's own key, `0700` |
| `$XDG_STATE_HOME/xianyu-cli/throttle.json` | the shared cooldown and request pacing |
| `$XDG_STATE_HOME/xianyu-cli/rates.json` | the cached exchange rate table |

`XIANYU_CONFIG` moves only `config.toml`; credentials and state stay under XDG,
so a relocated config cannot point the CLI at someone else's secrets.
