# Install

`xianyu` is one Go binary. Every release ships `checksums.txt` with a GitHub
provenance attestation, and each installer below verifies the checksum before it
writes the binary.

The first login downloads [Galleton](https://github.com/Microck/galleton), the
background program that keeps the login, from its GitHub release. The CLI checks
the file against a checksum built into the binary. This happens once. Searching
with `--guest` never needs it.

## Installer script

Installs the latest release into `~/.local/bin`. Set `XIANYU_INSTALL_DIR` to
choose another directory.

```bash
curl -fsSL https://xianyu.micr.dev/install.sh | sh
xianyu --version
```

## Homebrew

```bash
brew install Microck/tap/xianyu
xianyu --version
```

The tap ships a cask. The cask runs `xattr -d com.apple.quarantine` after
install, because Apple has not notarized the binary.

## Scoop

```powershell
scoop bucket add microck https://github.com/Microck/scoop-bucket
scoop install microck/xianyu
xianyu --version
```

## npm

```bash
npm i -g @microck/xianyu-cli
xianyu --version
```

The package name and the command differ. Install `@microck/xianyu-cli`, then run
`xianyu`. The package installs no scripts. The binary ships in a separate
platform package, for example `@microck/xianyu-cli-linux-x64`. npm installs only
the one that matches your OS and CPU, and the `xianyu` wrapper runs it. This
works on npm 12 and with `ignore-scripts=true`. If npm skips optional
dependencies, the wrapper exits with an error that names the platform package it
expected. Reinstall without `--omit=optional` or `--no-optional`.

## Arch Linux

```bash
yay -S xianyu-cli-bin
xianyu --version
```

The AUR package covers Linux amd64 and arm64.

## Release archives

Every release carries `xianyu_<version>_<os>_<arch>.tar.gz` for Linux and macOS, and `.zip` for Windows, on amd64 and arm64. Each archive holds the binary, `LICENSE` and `README.md`. `checksums.txt` sits beside the archives:

```bash
gh release download --repo Microck/xianyu-cli --pattern 'xianyu_*_linux_amd64.tar.gz'
gh release download --repo Microck/xianyu-cli --pattern checksums.txt
sha256sum -c --ignore-missing checksums.txt
```

The checksum file also has a GitHub provenance attestation:

```bash
gh attestation verify checksums.txt --repo Microck/xianyu-cli
```

## Go install

```bash
go install github.com/Microck/xianyu-cli/cmd/xianyu@latest
```

Go 1.25 or newer is required.

## Build from source

```bash
git clone https://github.com/Microck/xianyu-cli && cd xianyu-cli
make build     # bin/xianyu
```

```bash
make install   # the same binary into $GOBIN
```

Go 1.25 or newer is required (`go.mod`).

## Check the install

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

While a cooldown lasts, the gateway and session checks are skipped, because
sending them is what the cooldown forbids, and `doctor` exits `5`. Any other
failed check exits `1`.

## Upgrading

There is no `update` command. Reinstall with the channel you used before;
`xianyu --version` prints the build version. npm, Homebrew, Scoop and AUR
installs upgrade through their own package manager.

Version 0.2 and older kept the login in `$XDG_CONFIG_HOME/xianyu-cli/galleton/`.
The first command that needs the login moves it to the shared vault, so you stay
logged in. Run it with the proxy you used before: another one is refused. If you
had background renewal on, run `xianyu auth service enable` once more.

## Where things live

| path | holds |
|---|---|
| `$XDG_CONFIG_HOME/xianyu-cli/config.toml` | the five settings, world-readable, nothing secret |
| `$XDG_CONFIG_HOME/xianyu-cli/credentials.toml` | which engine session each profile uses, mode `0600` |
| `$XDG_CONFIG_HOME/galleton/` | the encrypted cookie vault, its key and the engine, `0700`; shared with other tools that use Galleton. `~/Library/Application Support/galleton` on macOS, `%AppData%\galleton` on Windows |
| `$XDG_STATE_HOME/xianyu-cli/throttle.json` | the shared cooldown and request pacing |
| `$XDG_STATE_HOME/xianyu-cli/rates.json` | the cached exchange rate table |

`XIANYU_CONFIG` moves only `config.toml`; credentials and state stay under XDG,
so a relocated config cannot point the CLI at someone else's secrets.
