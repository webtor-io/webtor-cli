# webtor-cli

Command-line client for [webtor.io](https://webtor.io): store torrents,
stream or download their content over plain HTTP, manage your library and
long-term Vault storage — from the terminal or from scripts.

```console
$ webtor add "magnet:?xt=urn:btih:08ada5a7a6183aae1e09d831df6748d566095a10"
id     08ada5a7a6183aae1e09d831df6748d566095a10
name   Sintel
size   129.2 MB
files  11

$ webtor ls 08ada5a7a6183aae1e09d831df6748d566095a10
$ webtor download 08ada5a7a6183aae1e09d831df6748d566095a10 Sintel.mp4
$ webtor play "magnet:?xt=urn:btih:..."          # straight into VLC
$ webtor url 08ada5a7a6183aae1e09d831df6748d566095a10 Sintel.mp4 | xargs mpv
```

Torrents, magnets and infohashes pipe straight in — `add` takes the payload,
every other command takes the resource id:

```console
$ cat file.torrent | webtor add
$ curl -sL https://example.com/file.torrent | webtor add
$ echo 08ada5a7a6183aae1e09d831df6748d566095a10 | webtor play
$ some-tool | webtor download --stdout Sintel.mp4 > out.mp4
```

## Install

**Homebrew** (macOS / Linux):

```console
$ brew install webtor-io/tap/webtor
```

**Prebuilt binaries** — grab the archive for your OS/arch from the
[latest release](https://github.com/webtor-io/webtor-cli/releases/latest)
(darwin / linux / windows, amd64 + arm64), unpack and put `webtor` on your
`PATH`:

```console
$ curl -sL https://github.com/webtor-io/webtor-cli/releases/download/v1.0.0/webtor_1.0.0_linux_amd64.tar.gz | tar xz webtor
$ sudo install webtor /usr/local/bin/
```

**Docker** — the image pairs naturally with the config-less env mode:

```console
$ docker run --rm -e WEBTOR_BACKEND=webui -e WEBTOR_API_KEY=... \
    ghcr.io/webtor-io/webtor-cli:latest info 08ada5a7a6183aae1e09d831df6748d566095a10
```

**From source** (Go 1.25+; note the binary lands as `webtor-cli`):

```console
$ go install github.com/webtor-io/webtor-cli@latest
```

## First run

`webtor` (or `webtor config init`) walks you through the setup:

1. **webtor.io account** *(recommended)* — logs the terminal in like `gh`:
   a one-time code, a browser confirmation on webtor.io, and the CLI gets
   its own revocable API key. Requires a [paid plan](https://webtor.io/donate).
2. **RapidAPI** — paste your key from the
   [webtor listing](https://rapidapi.com/webtor/api/torrents-api).
3. **Self-hosted** — point it at your own
   [rest-api](https://github.com/webtor-io/self-hosted) base URL.

Configuration lives in `~/.config/webtor/config.yaml`. The setup asks for
a download folder (default `~/Downloads/webtor`; `download_dir` in the
config, `WEBTOR_DOWNLOAD_DIR` in env mode) — `download` without `-o` lands
there, and `play` prefers a complete local copy from that folder over
streaming. API keys go to the OS
keyring (macOS Keychain, Windows Credential Manager, Linux Secret Service);
where no keyring is available they fall back to `credentials.yaml` (0600).
`WEBTOR_NO_KEYRING=1` forces the file. Multiple named contexts are supported:
`--context`, `webtor config use <name>`. CI needs no files at all:

```console
$ WEBTOR_BACKEND=webui WEBTOR_API_KEY=... webtor --json info <hash>
```

The `WEBTOR_*` variables configure this config-less mode as a set — they are
only read when `WEBTOR_BACKEND` is set, and never override file contexts.

## Commands

| | |
|---|---|
| `auth login` / `status` / `logout` | device-flow login, account info |
| `add` | store a magnet / infohash / `.torrent` / stdin |
| `info`, `ls` | inspect a stored torrent (`--tree`, `--all`, `--json`) |
| `download` | whole torrent / directories file-by-file with the torrent's layout preserved; single files by id/index/path, or by name when only one has it; resume; `--stdout` |
| `export`, `url` | resolve the short-lived export URLs / print the download URL |
| `play` | stream into a media player (`--player vlc` default, mpv/iina work too); picks the biggest video automatically, accepts a raw magnet |
| `library ls/add/rm/rename` | the account library (webtor.io accounts); `ls` takes `--type` (`all`, `torrents`, `uploads`, `links` by source; `movies`, `series`, `clips`, `other` by media), `--collection`, `--sort` (incl. year/rating), `--watched`; bare `webtor library` on a terminal opens an interactive browser |
| `collections [ls]/create/rename/delete/add/remove` | named sets of library items (webtor.io accounts), see below |
| `vault status/pledge/unpledge` | long-term storage; `pledge --wait` polls to completion; bare `webtor vault` on a terminal browses pledges interactively |
| `scan [DIR]` | list local `.torrent` files like the library (default: the download folder); interactive pick adds to the store and opens the action menu |
| `profile` | account profile |
| `doctor` | check the setup: config, API reachability, key, speed sample, player, output folder (`--json`, `--no-speed`) |
| `config init/show/use` | contexts |

**Interactive mode** (terminal only — scripts keep the old behavior): the
screens are arrow-key lists — ↑↓/jk move, the mouse works too (the row under
the pointer underlines like a link, click selects, wheel scrolls), typing filters live, Enter selects, Tab marks
in multi-select, **Esc goes one screen back, Ctrl-C quits**. Bare `webtor` opens the top menu (library / vault / profile);
`webtor <resource-id>` (or a magnet) opens the torrent's action menu —
play, browse the file tree (Enter descends, Esc ascends; a torrent's
single wrapper folder is skipped), download, library and vault actions in
one place; the same menu serves entries picked in the library and vault
browsers. The library browser has section (all / torrents / uploads /
links / movies / series / clips / other; all / movies / series on a
server from before library sections),
sort (recent / name, plus year and rating for movies/series) and
watched-filter (all / unwatched / watched) toggles, mirroring the web-ui
tabs. `play` asks which file when a
torrent has several (Enter = biggest video) and confirms on its own
screen; menu downloads run in the background and open the
download manager right away; the hint line shows "tab: downloads
(N active)" and Tab reaches the manager from anywhere. One torrent
downloads at a time — starting it again shows the running task instead
of queueing a rival. While a download runs the terminal itself reports
it: the tab/window title carries the percentage, and terminals that
support the progress escape (Windows Terminal, WezTerm, Ghostty,
ConEmu) draw a bar on the tab (`WEBTOR_NO_PROGRESS=1` leaves the tab alone). A desktop notification announces each
finished or failed download (`WEBTOR_NO_NOTIFY=1` turns them off); a task opens its own pause / resume / abort screen. Paused
downloads persist across sessions (running ones are parked as paused on
exit) and resume from the bytes on disk. `download -i` picks files from the list. Piped answers fall back to a numbered prompt (`b` = back,
`q` = quit); `WEBTOR_PLAIN_PICKER=1` forces it. Aliases: `dl` = download,
`p` = play, `lib` = library, `v` = vault, `i` = info, `u` = url.

**Collections** are private, flat, named sets of library items; an item may
be in any number of them. A `<collection>` is its id or its name (an exact
match first, then in any case); an unknown one exits with `5`, and nothing
creates a collection but `create`.

```
webtor collections                                  # ID  ITEMS  CREATED  NAME
webtor collections create Kids                      # an existing name, in any case, is returned as is
webtor collections add Kids 08ada5a7a6183aae1e09d831df6748d566095a10
webtor library ls --type movies --limit 1000 | webtor collections add Kids
webtor library ls --collection Kids
webtor collections remove Kids 08ada5a7a6183aae1e09d831df6748d566095a10   # stays in the library
webtor collections rename Kids Family
webtor collections delete Family                    # its items stay in the library
```

`add` without ids reads stdin: the first field of each line that is 40 hex,
so `library ls` output pipes in as is, sent 1000 at a time. `library ls`
lists one page (100 by default, `--limit` up to 1000, then `--offset`). Ids
that are not in the library are listed on stderr and exit with `5`; so does
`remove` for an id that is not in the collection. `delete` takes exactly one
argument (there is no `rm`: next to `remove` it would be a trap).

Every command takes `--json` for machine output; errors then mirror the API's
`{"error":{"code","message"}}` envelope on stderr. Exit codes: `2` usage,
`3` auth, `4` payment required, `5` not found, `6` unsupported on this
backend, `7` rate-limited/timeout, `8` private torrent this account cannot
use. Private (BEP 27) torrents play only for the account that added them with
its own tracker; their export links work for up to 24 h.

## AI agents

[`skills/webtor`](skills/webtor/SKILL.md) teaches Claude Code, Codex and other
agents that read `SKILL.md` to use this CLI: add your torrent, get a link,
download or play a file, sort the library, keep things in Vault. Install and
log in to `webtor` first, then add the skill:

```console
$ npx skills add webtor-io/webtor-cli
```

Or copy the `skills/webtor` folder into `~/.claude/skills/` (Claude Code) or
`~/.agents/skills/` (Codex).

## API

Built on [`api-sdk-go`](https://github.com/webtor-io/api-sdk-go); the API
reference lives at <https://api.webtor.io/v1/docs/index.html>.

## License

MIT
