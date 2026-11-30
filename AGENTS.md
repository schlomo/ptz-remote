# AGENTS.md

Guide for developing ptz-remote, for humans and AI agents. What users see
and do — the one-liner, options, the control page, tunnels — is in
[README.md](README.md); the security model and audit are in
[SECURITY.md](SECURITY.md). Keep those three in sync with the code.

## Commands

```bash
go test -race ./...                                       # all tests
go test -short ./...                                      # without the tests that build binaries
for os in darwin linux windows; do GOOS=$os go vet ./...; done
go run . --list                                           # cameras and ranges
go run . --listen 127.0.0.1:8080                          # no tunnel, local page
go run . --camera builtin-demo --listen 127.0.0.1:8080    # same with the simulated camera
scripts/build.sh v1.2.3                                   # release binaries into dist/ (macOS only)
scripts/update-cloudflared.sh [TAG]                       # re-pin the cloudflared the launchers fetch
```

CI (`.github/workflows/`) only calls `go vet`, `go test` and these scripts.

## What it is

One Go binary: finds a PTZ camera, serves an embedded control page over
HTTP on 127.0.0.1, and exposes it through a tunnel. Every page holding the
link (a random token in the URL fragment) shares control and sees all
changes. It sends only UVC pan/tilt/zoom control requests and never opens
the video stream, so video apps keep the camera.

## Layout

| file | what |
|---|---|
| `main.go` | flags, startup order, signal handling, `--list` output |
| `server.go` | HTTP routes, snapshots and long-poll, camera watcher, drive (knob) loop, viewers and latency, session end |
| `presets.go` | saved positions per camera in the user config dir (atomic writes) |
| `tunnels.go` | `--tunnel` plan (`auto` order), fallback while no link is out |
| `tunnel.go` | localhost.run SSH tunnel, cloudflared runner, DNS wait |
| `ngrok.go` | runs the user's `ngrok` agent, parses its JSON log |
| `agent_*.go` | starting tunnel agents so they outlive Ctrl+C but never ptz-remote: supervisor (macOS/Linux), job object (Windows) |
| `status.go` | terminal status line; plain log lines without a TTY |
| `camera/` | `Camera` interface; UVC over IOKit (darwin, cgo), V4L2 (linux), DirectShow COM (windows); `demo.go` the simulated `builtin-demo` camera |
| `web/index.html` | the whole page: one inline `<style>`, one inline `<script>` |
| `scripts/` | build, release, version, cloudflared pinning and monthly bump — CI only calls these |
| `.github/workflows/` | `ci.yml` (test on 3 OSes, release from `main`), `cloudflared.yml` (monthly re-pin) |
| `testdata/` | `fakecloudflared` for the launcher test |
| `docs/` | README images; retake `control-page.png` when the page changes visibly |
| `run.sh`, `run.ps1` | one-liner launchers: fetch latest ptz-remote and pinned cloudflared, verify SHA-256, cache, exec with cloudflared first on PATH |

## Architecture

**Camera.** `camera.Open("")` prefers the first camera whose pan or tilt
spans ≥ 60° (`State.Mechanical`), since webcams like the BRIO report ±10°
digital pan/tilt and often enumerate first. Pan/tilt are degrees (UVC uses
arcseconds), zoom is in the camera's own units (Osmo 100–1800, BRIO
100–500); the page shows zoom as value ÷ min. On macOS, `camera/uvc.go`
speaks UVC class requests (GET_CUR/MIN/MAX/RES/DEF, SET_CUR) for selectors
PanTilt Absolute 0x0D and Zoom Absolute 0x0B on the device's default pipe,
with the camera terminal ID parsed from the configuration descriptor
(fixtures in `camera/testdata`). Requests retry 3× because the Osmo answers
`kIOReturnAborted` (`0xe00002eb`) every few seconds; even then a read fails
now and then, so the background loops log camera errors only after 2 s of
failures (`cameraTrouble`).

**State sharing.** The server keeps one `snapshot` (camera state, presets,
viewer count, `ended`) with a version. Pages long-poll `GET /api/state?since=N`
and get the next version the moment anything changes; the watcher reads the
camera every 500 ms so moves from the camera's own joystick or app show up
too. Snapshots dedupe: no new version unless something visible changed.
Viewers are counted by a random per-page id; each page reports its measured
round trip (`rtt=`) for the terminal status line.

**Moving.** Sliders, keys, home and presets send absolute targets
(`POST /api/move`, `POST /api/preset`). The knob sends only rates
(`POST /api/drive`, °/s); the server's steer loop advances the target every
50 ms. A drive stops after 1 s without renewal (the page renews every 300 ms),
on a zero rate, or on any absolute move. It starts from a fresh camera read,
not the cached state, or the camera jumps back.

**Ending.** On Ctrl+C or SIGTERM the server sets `ended`, publishes it,
refuses further changes (410), waits 1.5 s if pages are connected, then
cancels the context that tears down the tunnel; the background loops finish
before the camera closes. A second Ctrl+C kills at once. Pages show
"session has ended"; after 8 s of failed polls they show "connection lost"
and keep retrying.

**Tunnels.** `planTunnels` turns `--tunnel` into an ordered list; `auto` is
ngrok → cloudflared, whichever is on PATH; the one-liners put a pinned
cloudflared first on PATH.
`runTunnels` moves to the next one only while no link has been announced; a
tunnel failing after its link is out ends the session, since that link is
dead. Every tunnel forwards to the hardened local `http.Server` (timeouts,
header limits), never to an ad-hoc server. `--listen` without `--tunnel`
means no tunnel; with one, the tunnel forwards to that listener.

**Terminal.** With a TTY, the status line (tunnel progress, then viewers and
latency) is redrawn with `\r` and spaces (works on Windows consoles without
ANSI); log output goes through it. Without a TTY, statuses become
timestamped log lines on stderr. When stdout is not a terminal it carries
only the share link.

## Invariants

- Nothing from the network chooses a USB request type, selector, length or
  V4L2/COM control. Only pan, tilt and zoom values pass, clamped to the
  camera's range. Adding a capability means adding a route on purpose and
  updating SECURITY.md.
- All routes but `GET /` need the bearer token, compared in constant time.
  JSON bodies are ≤ 1 KiB with unknown fields rejected.
- The page has exactly one inline `<script>`; the CSP allows it by SHA-256
  hash, computed at startup from the embedded file. No inline event
  handlers, no external resources. Server and device text goes in via
  `textContent` only.
- Text from tunnel clients and devices is validated or escaped before it
  reaches the terminal (announced URLs must be HTTPS with a plain hostname).
- Credentials are pure injection: ngrok reads its own config or
  `NGROK_AUTHTOKEN`; this code never reads, parses or passes them.
- The cloudflared the launchers fetch is pinned in `scripts/cloudflared.lock`
  (published with each release) and verified by SHA-256 before it runs.

## Releases

Trunk-based: every push to `main` that passes CI (Linux, macOS, Windows) is
released. `scripts/version.sh` derives `VERSION` (major.minor) plus the
number of commits since `VERSION` last changed as patch; edit `VERSION` to
start a new line at .0. `scripts/release.sh` builds on macOS (cgo for IOKit,
cross-compiles everything else) and creates the GitHub release with the
binaries, `SHA256SUMS`, `cloudflared.lock`, `run.sh` and `run.ps1`;
it does nothing if the release exists. Keep logic in scripts, not in the
workflow YAML.

On the 1st of each month `.github/workflows/cloudflared.yml` runs
`scripts/bump-cloudflared.sh`: it re-pins the latest cloudflared and, if that
changed the lock, commits it to `main` and starts CI there (pushes with
`GITHUB_TOKEN` start no workflows), which releases it.

## Verifying on hardware

Use a real PTZ camera (development used a DJI Osmo Pocket 4P and a Logitech
BRIO). Shell tools cannot read the video on macOS without a camera
permission, so verify moves by reading back state: `go run . --list`, or
`GET /api/state?since=0&viewer=check-0001` with the token. Drive the page
in a browser at phone size (375 px wide) too; touch differs from mouse.

## Tried and rejected — don't try again

- **Server-sent events.** Cloudflare quick tunnels never deliver streamed
  responses. Long-polling works through every proxy.
- **libusb / pyusb on macOS.** They claim the interface and fail while the
  camera is in use. IOKit `DeviceRequestTO` on the default pipe needs no
  claim.
- **Knob as a stream of absolute steps.** The Osmo reaches any target within
  ~300 ms and stops, and its speed cannot be set, so steps sent once per
  round trip stutter. Hence rate drive on the server.
- **localhost.run via `client.Listen`.** Hangs: the server only accepts the
  literal bind address `localhost`; send `tcpip-forward` manually. Its
  `exec` request never gets a reply: send with `wantReply=false`. As a
  default it is out: ~1 s round trips, 30 s stalls, new URL after reconnect.
- **cloudflared as a Go library.** Not published as one; needs its `replace`
  directives (forked quic-go) copied and maintained.
- **cloudflared embedded in the binary.** Tripled the binary size, needed a
  build tag, unpacking, license redistribution and a ptz-remote release for
  every cloudflared update. The launchers fetch it instead; installed users
  get it from their package manager.
- **Checksums from cloudflared release notes.** Wrong for the macOS archives
  (computed before signing). Pin GitHub's asset digests instead.
- **ngrok Go SDK.** Takes the token only from code or `NGROK_AUTHTOKEN`, not
  from `ngrok config add-authtoken`; supporting that would mean parsing
  ngrok's config for a secret. Run the agent instead.
- **Announcing a cloudflared link right away.** Resolvers then cache
  "not found" for a while; wait until 1.1.1.1 resolves it (announce anyway
  with a warning if that check fails). Copy the URL out of the scanner
  buffer before using it in a goroutine.
- **`pointerup` alone ends the knob.** Lost pointer capture, blur, hidden
  tabs and page unloads must stop the drive too, or the camera keeps going
  for up to a second.
- **Number keys by `e.key`.** Non-US layouts and Shift change it; use
  `e.code` (`Digit1`, `Numpad1`).
- **Tunnel agents in our process group.** Ctrl+C in a terminal reaches the
  whole group, so ngrok/cloudflared quit before pages learn the session
  ended.
- **Tunnel agents merely in their own process group.** Then a `kill -9` of
  ptz-remote leaves them running. On macOS/Linux, `agentCommand` starts
  ptz-remote itself as a supervisor (`__supervise-agent`) in a new process
  group; it stops the agent when its stdin closes, which the kernel does
  however ptz-remote ends. Linux `Pdeathsig` is no answer: it is tied to the
  forking thread and macOS lacks it. On Windows a kill-on-close job object
  does the same.
- **Logging every failed camera read.** The Osmo aborts single requests even
  after retries; that is noise, not trouble.
- **`exit` in `run.ps1`.** Under `irm | iex` it closes the user's PowerShell.
  `??` breaks Windows PowerShell 5.1.
- **`crypto.randomUUID` / `crypto.subtle` in the page.** Unavailable on
  plain-HTTP pages from LAN addresses (`--listen`); use `getRandomValues`.
- **Request signing to make plain HTTP safe.** An attacker who can change
  traffic can change the page's script too. Plain HTTP is for use behind an
  HTTPS proxy.
- **Slider drag threshold as a fraction of the slider.** Finger jitter turned
  taps into tiny drags on phones; use pixels.
- **`cmd | grep -q` under `set -o pipefail`.** `grep -q` exits early, the
  writer gets SIGPIPE and the pipeline fails. Capture output first.

## Testing

`launcher_test.go` serves a fake release (this checkout's binary and a fake
cloudflared from `testdata/fakecloudflared`) and runs `run.sh` via
`sh -s --` or `run.ps1` via Windows PowerShell, as the one-liners do: fetch,
cache, checksum refusal, options with spaces, cloudflared on PATH.
`PTZ_REMOTE_RELEASE` and `PTZ_REMOTE_CLOUDFLARED_RELEASES` point the
launchers at it. `main_e2e_test.go` builds the real binary and drives it with
`--camera builtin-demo` over HTTP (page, auth, move, drive, presets, SIGTERM)
on every CI OS; `go test -short` skips it. The demo camera is a full
`Camera` implementation shaped like the Osmo, moving at a fixed speed, so it
also serves demos and README screenshots. Server unit tests use their own
instant `fakeCamera`.

## Testing gotchas

- `pgrep -f`/`pkill -f` patterns match the shell running them; use specific
  paths.
- macOS `script` buffers its log file until exit, so a TTY status line looks
  stale while running.
- Navigating a browser to the same URL with only the fragment changed does
  not reload the page; add a query string.
- The camera can be used by several ptz-remote processes at once on macOS;
  parallel tests then see each other's moves.
- CI runners have no cameras: tests that need one use `builtin-demo`, and
  nothing may rely on the camera list being non-empty.
- Windows PowerShell 5.1 started from pwsh (CI's shell) inherits pwsh's
  `PSModulePath` and loses built-in cmdlets like `Get-FileHash`; the launcher
  test drops that variable.
- Don't run `run.ps1` with pwsh on macOS: its final `& $bin` hands the
  Windows `.exe` to the default app (e.g. Parallels).
