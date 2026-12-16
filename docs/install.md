---
id: "install"
title: "Install \u0026 run"
scope: "Per-platform install on Windows, macOS, and Linux — `go install`, building from source, PATH setup, verifying, running, and the optional headless browser."
topic: "reference"
status: "current"
superseded_by: []
updated: 2026-12-16
depends_on: ["web.md", "configuration.md", "mcp.md", "presets.md"]
sources: ["../.goreleaser.yaml", "../Makefile"]
---
# Installing & running gocrawl

How to install, build, and run `gocrawl` on **Windows**, **macOS**, and **Linux**.

`gocrawl` is a single self-contained binary with no runtime dependencies — except for
[headless rendering](#headless-rendering-optional), which needs a Chromium-class browser.

## Prerequisites

| What | When you need it | Notes |
| --- | --- | --- |
| [**Go 1.27+**](https://go.dev/dl/) | To `go install` or build from source | Not needed if you download a prebuilt binary. Check with `go version`. |
| **Git** | Only to build from source | [git-scm.com/downloads](https://git-scm.com/downloads) |
| **Chrome / Chromium / Edge** | Only for `--render headless` | Must be on `PATH`. See [Headless rendering](#headless-rendering-optional). |
| **Docker** | Only to [run the container image](#run-with-docker) | Not needed for the binary. |

## Download a prebuilt binary (all platforms)

Every tagged release publishes binaries for linux/darwin/windows (amd64/arm64) on the
[GitHub Releases page](https://github.com/Patience-dot-devl/gocrawl/releases), built by
[GoReleaser](../.goreleaser.yaml). These binaries and the [container image](#run-with-docker)
are the only builds with the [web UI](web.md) baked in. Download the archive for your
platform, extract it, and put `gocrawl` on your `PATH`.

## Install with `go install` (all platforms)

The simplest route if you have Go. This compiles and drops the binary in your Go bin
directory:

```sh
go install github.com/Patience-dot-devl/gocrawl/cmd/gocrawl@latest
```

The binary lands in `$(go env GOBIN)`, or `$(go env GOPATH)/bin` if `GOBIN` is unset.
For the `gocrawl` command to work from anywhere, that directory must be on your `PATH`.

`@latest` resolves to the newest **stable** release and skips pre-releases such as
`v1.0.0-beta.4`, so it can be older than the newest release on the
[Releases page](https://github.com/Patience-dot-devl/gocrawl/releases). To install a
pre-release, or any other specific release, name its tag:

```sh
go install github.com/Patience-dot-devl/gocrawl/cmd/gocrawl@v1.0.0-beta.4
```

`go install` compiles straight from source, which does **not** build the web frontend —
`gocrawl serve` will work, but `/` serves a placeholder page instead of the real UI. Either
use a prebuilt binary above, or build from source with `make web-build && make build` (see
[Build from source](#build-from-source) and the [Web UI guide](web.md)).

### Putting the Go bin directory on your PATH

The quickest way is to let `gocrawl` do it for you. Run it once by its full path — it
detects where it lives and, if that directory isn't on your `PATH`, offers to add it:

```sh
# macOS / Linux (adjust if GOBIN is set)
"$(go env GOPATH)/bin/gocrawl" path
```

```powershell
# Windows
& "$(go env GOPATH)\bin\gocrawl.exe" path
```

On macOS/Linux it appends a line to your shell profile (`~/.zshrc`, `~/.bashrc`,
`~/.bash_profile`, or fish's `config.fish`, picked from your `$SHELL`). On Windows it updates
your user `PATH` in the registry. It's safe to re-run — it does nothing if you're already set
up — and pass `--yes` to skip the prompt. Then restart your terminal.

Prefer to do it by hand? The manual steps per platform:

<details>
<summary><b>macOS / Linux</b> (bash or zsh)</summary>

```sh
# See where Go installs binaries
go env GOPATH        # e.g. /Users/you/go  →  binaries in /Users/you/go/bin

# Add it to your shell profile (~/.zshrc on macOS, ~/.bashrc on most Linux)
echo 'export PATH="$PATH:$(go env GOPATH)/bin"' >> ~/.zshrc
source ~/.zshrc
```
</details>

<details>
<summary><b>Windows</b> (PowerShell)</summary>

The installed binary is `gocrawl.exe`. Find and add the Go bin dir to your user `PATH`:

```powershell
# See where Go installs binaries
go env GOPATH        # e.g. C:\Users\you\go  →  binaries in C:\Users\you\go\bin

# Add it to your user PATH permanently
$gobin = "$(go env GOPATH)\bin"
[Environment]::SetEnvironmentVariable(
  "Path", "$([Environment]::GetEnvironmentVariable('Path','User'));$gobin", "User")
```

Close and reopen your terminal afterwards so the new `PATH` takes effect.
</details>

## Build from source

```sh
git clone https://github.com/Patience-dot-devl/gocrawl
cd gocrawl
```

**macOS / Linux** (uses the [`Makefile`](../Makefile)):

```sh
make build          # produces ./gocrawl
make install        # or install into your Go bin dir (go install ./cmd/gocrawl)
```

**Windows** (PowerShell — `make` is usually not present, so call `go` directly):

```powershell
go build -o gocrawl.exe ./cmd/gocrawl     # produces .\gocrawl.exe
# or install into your Go bin dir:
go install ./cmd/gocrawl
```

> The plain `go build` / `go install` commands work identically on every platform if you
> prefer not to use `make`.

`make build` alone embeds a placeholder page for `gocrawl serve`'s web UI, needing no Node. To
build the real UI in (requires Node), run `make web-build` first — see the
[Web UI guide](web.md). `make build` prints a warning when it embeds the placeholder.

## Run with Docker

Each release also publishes a container image with the web UI built in:

```sh
docker run --rm -p 127.0.0.1:8080:8080 -v gocrawl:/home/nonroot/.gocrawl \
  ghcr.io/patience-dot-devl/gocrawl:1.0.0-beta.4
```

It starts `gocrawl serve` and prints a link with an access token (`docker logs <container>`
shows it again); open that link rather than plain `http://localhost:8080`. See
[Running in Docker](web.md#running-in-docker) for the token, what the volume holds, why the
port is published on loopback, and what the image can't do (headless rendering). `make docker` builds the same image from a checkout.

`latest` moves only on stable releases. While every release is a pre-release (such as
`1.0.0-beta.4`), `latest` does not exist yet: use the version tag, for example
`ghcr.io/patience-dot-devl/gocrawl:1.0.0-beta.4`.

## Verify the install

```sh
gocrawl --version
gocrawl --help
gocrawl analyzers list
```

`gocrawl --version` prints the release you installed, without the leading `v`:

| Installed with | `--version` shows |
| --- | --- |
| Prebuilt binary or container image | The release version, for example `1.0.0-beta.4` |
| `go install ...@<version>` | The module version Go resolved, for example `0.10.0` |
| `make build` / `go build` in a Git checkout | A Git-based pseudo-version, for example `1.0.0-beta.1.0.20261110070509-5475e6b0fd16+dirty` (`+dirty` means uncommitted changes) |
| A build with no version information | `dev` |

Releases v0.8.0 through v1.0.0-beta.1 installed with `go install` print `0.8.0` whatever their
real version. To see which version a binary really holds, ask Go:

```sh
go version -m "$(which gocrawl)"
```

The `mod` line names the module version.

On Windows, if `gocrawl` isn't found but you built locally, run it as `.\gocrawl.exe` from
the build directory, or finish the [PATH setup](#putting-the-go-bin-directory-on-your-path).

## Running gocrawl

The command is identical across platforms — on Windows the binary is `gocrawl.exe`, but you
can still type `gocrawl` once it's on your `PATH`.

```sh
# Crawl one level deep and write a JSON report
gocrawl crawl https://example.com --depth 1 --out report.json

# CSV with a page cap and higher concurrency
gocrawl crawl https://example.com --max-pages 200 --concurrency 8 --format csv --out report.csv

# Self-contained HTML report to open in a browser
gocrawl crawl https://example.com --format html --out report.html

# Run gocrawl with no arguments for an interactive menu
gocrawl
```

See the [Quick start](../README.md#quick-start) and [Configuration guide](configuration.md)
for every flag and option.

### Long crawls and screen lock (macOS)

gocrawl raises no power assertion by default, so a long crawl can be paused if macOS goes to
**idle sleep** — locking the screen alone keeps the crawl running, but the idle-sleep timer
(especially on battery) will suspend the process and drop in-flight connections. The
interactive menu (`gocrawl` with no arguments) has a **"Keep this Mac awake while crawling?"**
toggle that holds a `caffeinate -i` power assertion for the duration of the crawl. For a
non-interactive `gocrawl crawl …`, wrap it yourself:

```sh
caffeinate -i gocrawl crawl https://example.com --out report.json
```

`caffeinate` exits when gocrawl finishes, so the assertion is scoped to the crawl.

### A note on file paths

`--out` accepts platform-native paths:

- **macOS / Linux:** `--out reports/site.json`
- **Windows (PowerShell / cmd):** `--out reports\site.json` (or forward slashes — both work)

## Headless rendering (optional)

`--render headless` renders pages in a real browser tab (running JavaScript) and captures
lab-mode Core Web Vitals (LCP, FCP, CLS, TBT, TTFB) for the `perf` analyzer. This requires a
**Chromium-class browser — Chrome, Chromium, or Microsoft Edge — discoverable on `PATH`**.
`gocrawl` launches it; it does not download one for you. If none is found, the crawl fails
fast with a launch error (raw crawling still works without a browser).

```sh
gocrawl crawl https://example.com --render headless --format html --out report.html
```

| OS | Getting a compatible browser |
| --- | --- |
| **macOS** | Install [Google Chrome](https://www.google.com/chrome/) (or `brew install --cask chromium` / `google-chrome`). chromedp finds Chrome in `/Applications` automatically. |
| **Linux** | Install Chrome or Chromium via your package manager, e.g. `sudo apt install chromium` (Debian/Ubuntu) or `sudo dnf install chromium` (Fedora). On headless servers it runs without a display. |
| **Windows** | Google Chrome or Microsoft Edge (preinstalled on Windows 10/11) both work; chromedp locates them automatically. |

## Use as an MCP server

`gocrawl mcp` runs it as a Model Context Protocol server over stdio so agent tools can drive
crawls. The `gocrawl` command must be on the client's `PATH` (or referenced by absolute path
— `C:\Users\you\go\bin\gocrawl.exe` on Windows). See the [MCP server guide](mcp.md).

## Use from Claude Code (plugin)

This repository is also a Claude Code plugin marketplace. Its `gocrawl` plugin registers the
MCP server (`gocrawl mcp`) and adds the `site-report` skill, which turns a one-line prompt into
a styled SEO, GEO, site-health or SEA report (see [Report presets](presets.md)). In Claude Code:

```text
/plugin install gocrawl --marketplace Patience-dot-devl/gocrawl
```

The plugin's MCP server runs the `gocrawl` binary from your `PATH`, so install gocrawl first by
one of the methods above. If it's missing, the skill installs it for you and uses the CLI until
the next session starts the MCP server.

## Troubleshooting

| Symptom | Fix |
| --- | --- |
| `command not found: gocrawl` / `'gocrawl' is not recognized` | The Go bin dir isn't on your `PATH`. Run `gocrawl path` (by full path — see [PATH setup](#putting-the-go-bin-directory-on-your-path)) to add it, then restart your terminal. |
| `go: command not found` | Install [Go 1.27+](https://go.dev/dl/) and reopen your terminal. |
| `launching headless browser: ...` | No Chrome/Chromium/Edge on `PATH` — install one (see [Headless rendering](#headless-rendering-optional)) or drop `--render headless`. |
| `gocrawl --version` shows an older version than you just installed | An older `gocrawl` comes first on your `PATH`. `which -a gocrawl` (macOS / Linux) or `where.exe gocrawl` (Windows) lists every copy; delete the stale one or reorder your `PATH`. If the version is still too old, `@latest` may have skipped a pre-release: see [Install with `go install`](#install-with-go-install-all-platforms). |
| `make: command not found` (Windows) | Use the `go build` / `go install` commands directly — see [Build from source](#build-from-source). |
