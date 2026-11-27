# <img src="logo.svg" width="40" align="top" alt=""> ptz-remote

Let people in a video call steer the PTZ webcam on your computer from their
browser. You run one command and paste the link it prints into the meeting
chat; they need no account and no install. Works next to Google Meet, Zoom,
Teams or whatever carries the video.

macOS / Linux:

```bash
curl -fsSL https://github.com/schlomo/ptz-remote/releases/latest/download/run.sh | sh
```

Windows (PowerShell):

```powershell
irm https://github.com/schlomo/ptz-remote/releases/latest/download/run.ps1 | iex
```

Ctrl+C ends the session and the link stops working.

---

## Using it

The command finds your PTZ camera, opens a public HTTPS link and prints it:

```
share this link with the remote participants …
    https://….trycloudflare.com/#Xy…
viewers: 2 connected | latency: 80-140 ms, avg 104 ms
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

### Options

Pass options after `sh -s --`, e.g. `… | sh -s -- --camera osmo`, or to the
binary directly. In PowerShell:

```powershell
& ([scriptblock]::Create((irm https://github.com/schlomo/ptz-remote/releases/latest/download/run.ps1))) --camera osmo
```

| option | default | meaning |
|---|---|---|
| `--camera TEXT` | first motorized PTZ camera | pick a camera by part of its name |
| `--list` | | show cameras with their pan/tilt/zoom ranges and exit |
| `--tunnel NAME` | `auto` | how people reach you, see below |
| `--listen ADDR` | | serve plain HTTP on `ADDR` (e.g. `:8080`) instead of a tunnel; with `--tunnel` too, the tunnel forwards to it |
| `--token TEXT` | random | fixed secret for the link (at least 22 characters) |
| `--version` | | print the version |

Without `--camera`, cameras with a real motorized head (like the DJI Osmo
Pocket) win over webcams with digital pan/tilt (like the Logitech BRIO).

### Tunnels

`auto` uses the first of these that works:

1. **ngrok**, if you have the [ngrok agent](https://ngrok.com/download) set
   up (`ngrok config add-authtoken …` or `NGROK_AUTHTOKEN`). Fastest: the link
   is up in a second. Visitors click through ngrok's notice page once, the
   free plan allows about 20,000 requests a month (an open page makes about
   900 an hour), and free links contain your public IP address.
2. **cloudflared**, if installed.
3. **cloudflared bundled** in ptz-remote — nothing to install, no account.
   The link appears after 10–40 s, once it works worldwide.

`--tunnel ngrok`, `cloudflared` or `localhost.run` (SSH, port 22) force one;
`none` serves plain HTTP on `:8080`.

### Running as a service or in a container

`--listen :8080` serves plain HTTP without a tunnel, for running behind your
own HTTPS reverse proxy. When stdout is not a terminal it carries only the
link, one line, and stderr gets plain log lines; `ptz-remote > link.txt`
keeps the link where a script can pick it up. SIGTERM ends the session like
Ctrl+C.

### Platforms

- **macOS** — works while other apps use the camera; no permission prompt,
  since ptz-remote never reads video.
- **Linux** — uses V4L2; your user needs access to `/dev/video*` (usually
  the `video` group).
- **Windows** — uses DirectShow.

Saved positions live in your user config directory (`ptz-remote/presets.json`).

### Security

A link holder can move the camera and save positions — nothing else: no
video, no files, no other camera settings. The secret part of the link sits
after `#`, which browsers never send to servers, so it stays out of tunnel
logs. Details in [SECURITY.md](SECURITY.md).

## Developing

See [AGENTS.md](AGENTS.md) — written for humans and AI agents alike.

## License

[Apache License 2.0](LICENSE). Release binaries bundle the unmodified
official [cloudflared](https://github.com/cloudflare/cloudflared) (Apache
License 2.0, © Cloudflare, Inc.); its license ships with every release as
`cloudflared-LICENSE.txt`.
