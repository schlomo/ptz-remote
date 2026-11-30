# <img src="logo.svg" width="40" align="top" alt=""> ptz-remote

Easy, secure remote control for the PTZ camera on your computer. Run
ptz-remote, share the link it prints, and whoever has the link steers the
camera from any browser: no account, no install, no video passing through.

<img src="docs/control-page.png" width="400" alt="The control page: tilt slider left, pan slider below, zoom slider right, a steering knob in the middle and saved positions 1–3 in the corners">

Where it comes in handy:

- **Video calls** — remote participants point your camera at the whiteboard
  or whoever is speaking, next to Google Meet, Zoom, Teams or any other app.
- **Teaching, demos, labs** — remote viewers look around a setup on their own.
- **Your phone as a remote** — steer the camera on your desk from across the
  room.

Install it once ([Installing](#installing)) and run:

```bash
ptz-remote
```

Or try it right away without installing, on macOS / Linux:

```bash
curl -fsSL https://github.com/schlomo/ptz-remote/releases/latest/download/run.sh | sh
```

Windows (PowerShell):

```powershell
irm https://github.com/schlomo/ptz-remote/releases/latest/download/run.ps1 | iex
```

No PTZ camera at hand? Add `--camera builtin-demo` (after `sh -s --` for
the one-liner) for a simulated one.

Ctrl+C ends the session and the link stops working.

---

## Using it

ptz-remote finds your PTZ camera, opens a public HTTPS link and prints it:

```
10:05:17 camera: "OsmoPocket4P-ANHWP6U006YBQA"
10:05:17 local control page: http://127.0.0.1:49321/#KstSUgtuGWbNLpD3-D_Hww
10:05:22 tunnel: ngrok is up
10:05:22 share this link; anyone who has it can steer the camera, so keep it off shared screens:

    https://xxxx-xxxx-xxxx.ngrok-free.app/#KstSUgtuGWbNLpD3-D_Hww
viewers: 2 connected | latency: 32-149 ms, avg 90 ms
```

Everyone with the link shares control and sees every change live, including
moves made with the camera's own joystick or app. The link is the password:
anyone who has it can move the camera until you press Ctrl+C. Each run makes
a new link.

### The control page

- **Sliders** — tilt left, pan below, zoom right. The dot is where the camera
  points, the ring where it is heading. Drag, or tap a spot to go there.
- **Knob** in the middle — steers like the camera's joystick: further out is
  faster, slower when zoomed in. Let go to stop.
- **Corners** — ⌂ goes to the camera's home position; 1–3 are saved
  positions shared by everyone. Tap to go there, hold to save the current
  view.
- **Keys** — arrows move, +/− zoom, H home, 1–3 positions (hold to save).

When you end the session, open pages say so. If your computer just drops off,
pages show "connection lost" and reconnect by themselves when it is back.

## Installing

ptz-remote is a single binary. Download the one for your system from the
[latest release](https://github.com/schlomo/ptz-remote/releases/latest)
(checksums in `SHA256SUMS`) and put it on your PATH, e.g. on an Apple
Silicon Mac:

```bash
mkdir -p ~/.local/bin
curl -fsSL -o ~/.local/bin/ptz-remote https://github.com/schlomo/ptz-remote/releases/latest/download/ptz-remote-darwin-arm64
chmod +x ~/.local/bin/ptz-remote
```

Binaries: `darwin-arm64`, `darwin-amd64`, `linux-amd64`, `linux-arm64`,
`windows-amd64.exe`, `windows-arm64.exe`. To update, download again.

An installed ptz-remote needs a tunnel client on PATH, see [Tunnels](#tunnels).
We recommend the [ngrok agent](https://ngrok.com/download) with a free ngrok
account for the best performance. Otherwise use Cloudflare's cloudflared,
which needs no account: `brew install cloudflared`,
`winget install Cloudflare.cloudflared` or
[other ways](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/).

The one-liners above need nothing installed: on each run they fetch the
latest ptz-remote and the cloudflared version it pins into a cache directory
(once per version), verify both by SHA-256 and pass options on:
`… | sh -s -- --camera osmo`.

### Options

- `--camera NAME` — pick a camera by part of its name, e.g. `osmo`;
  `builtin-demo` for a simulated one. Default: the first motorized PTZ
  camera.
- `--list` — show cameras with their pan/tilt/zoom ranges and exit.
- `--tunnel NAME` — how people reach you, see [Tunnels](#tunnels). Default:
  `auto`.
- `--listen ADDR` — serve plain HTTP on `ADDR`, e.g. `:8080`, instead of a
  tunnel; with a tunnel set too, the tunnel forwards to it.
- `--token TEXT` — fixed secret for the link, at least 22 characters.
  Default: random.
- `--version` — print the version.

Without `--camera`, cameras with a real motorized head (like the DJI Osmo
Pocket) win over webcams with digital pan/tilt (like the Logitech BRIO).

### Tunnels

`auto` uses the first of these that works:

1. **ngrok** (recommended), if you have the [ngrok agent](https://ngrok.com/download)
   set up with a free account (`ngrok config add-authtoken …` or
   `NGROK_AUTHTOKEN`). Best performance: the link is up in a second and
   steering felt smoothest in our tests. Visitors click through ngrok's
   notice page once, the free plan allows about 20,000 requests a month (an open page makes about
   900 an hour), and free links contain your public IP address.
2. **cloudflared** — otherwise; needs no account, the one-liners bring it along. The
   link appears after 10–40 s, once it works worldwide.

`--tunnel ngrok`, `cloudflared` or `localhost.run` (SSH, port 22) force one;
`none` serves plain HTTP on `:8080`.

### Running as a service or in a container

For a permanent setup with a link that never changes, run
`ptz-remote --listen :8080 --token <secret>` behind your own HTTPS reverse
proxy; the link is then `https://<your proxy>/#<secret>`. When stdout is not
a terminal it carries only the link, one line, and stderr gets plain log
lines, so `ptz-remote > link.txt` hands the link to a script. SIGTERM ends
the session like Ctrl+C.

### Platforms

- **macOS** — works while other apps use the camera; no permission prompt,
  since ptz-remote never reads video.
- **Linux** — uses V4L2; your user needs access to `/dev/video*` (usually
  the `video` group).
- **Windows** — uses DirectShow.

Saved positions live in your user config directory, e.g.
`~/Library/Application Support/ptz-remote/presets.json` on macOS,
`~/.config/ptz-remote/presets.json` on Linux and
`%AppData%\ptz-remote\presets.json` on Windows.

### Security

A link holder can move the camera and save positions — nothing else: no
video, no files, no other camera settings. The secret part of the link sits
after `#`, which browsers never send to servers, so it stays out of tunnel
logs. Details in [SECURITY.md](SECURITY.md).

## Developing

See [AGENTS.md](AGENTS.md) — written for humans and AI agents alike.

## License

[Apache License 2.0](LICENSE).
