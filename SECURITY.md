# Security

Goal: whoever holds the link can steer the camera and nothing else; everyone
else can do nothing beyond loading the static page.

## Model

- **Credential:** a random 128-bit token (`--token` must be ≥ 22 characters),
  generated per run, carried in the URL fragment and sent as
  `Authorization: Bearer`. Fragments never reach servers, so the token is not
  in tunnel or proxy access logs or referrers (it is in the viewer's own
  browser history). Compared in constant time.
- **Attack surface:** five routes, nothing else.

  | route | auth | does |
  |---|---|---|
  | `GET /` | none | the embedded static page |
  | `GET /api/state?since=N&viewer=ID[&rtt=MS]` | token | long-poll for the next state snapshot; `rtt` is the page's measured round trip, shown in the terminal |
  | `POST /api/move` | token | absolute pan/tilt/zoom, clamped to the camera's range |
  | `POST /api/preset` | token | save/recall slot `1`–`3` |
  | `POST /api/drive` | token | pan/tilt at a rate (clamped to ±180°/s); stops after 1 s without renewal, on a zero rate or on any other move |

- **USB/OS surface:** the only device writes are UVC `SET_CUR` for PanTilt
  Absolute and Zoom Absolute (macOS), `VIDIOC_S_CTRL` for the three matching
  V4L2 controls (Linux) and `IAMCameraControl::Set` for Pan/Tilt/Zoom
  (Windows). No request type, selector, length or extension unit is ever taken
  from the network.
- **Input:** JSON bodies ≤ 1 KiB, unknown fields rejected, numbers clamped,
  slots validated, viewer ids `[A-Za-z0-9-]{8,64}`, `rtt` an integer
  0–60000. The terminal status line prints only numbers derived from it,
  never text from the network.
- **Browser:** CSP `default-src 'none'` with the page script allowed by its
  SHA-256 hash, `frame-ancestors 'none'`, `no-referrer`, `nosniff`; all
  device- and server-supplied text is rendered with `textContent`. The custom
  `Authorization` header makes cross-site requests fail their preflight.
- **Availability:** server timeouts (header/read 10 s, write 35 s, idle 60 s,
  8 KiB headers); at most 64 parked long polls (extra polls answer
  immediately), at most 32 tracked viewers (oldest forgotten), at most 64
  concurrent tunnel channels. Camera access is serialized.
- **Launchers:** `run.sh` and `run.ps1` take ptz-remote's SHA-256 from the
  release's `SHA256SUMS` and cloudflared's from the release's
  `cloudflared.lock` (GitHub's digests of Cloudflare's assets, pinned by
  `scripts/update-cloudflared.sh`) and refuse any download that differs.
  ptz-remote itself runs whatever `ngrok` or `cloudflared` is first on PATH.
- **ngrok:** runs the user's `ngrok` agent, which reads its own credentials;
  ptz-remote never sees them. Only HTTPS URLs with a plain hostname are
  announced; ngrok error text is printed escaped. Free ngrok URLs contain the
  host's public IP address.
- **Exposure:** tunnel modes listen on 127.0.0.1 only, unless `--listen`
  names another address. After the session ends, moves, drives and preset
  saves are refused (HTTP 410). The localhost.run SSH
  host keys are pinned and its announced address must match
  `*.lhr.life`/`*.localhost.run`; handshake and keepalives time out.
- **Presets:** stored per camera under the user config dir (0600, atomic
  write); an unreadable file is ignored instead of blocking startup.

## Known limits (by design)

- The tunnel provider (Cloudflare, ngrok or localhost.run) terminates TLS and can
  see requests, including the token header. Use `--tunnel none` on a trusted
  network if that matters.
- `--listen` (without `--tunnel`) and `--tunnel none` serve plain HTTP and expect an HTTPS reverse
  proxy in front for remote use. Without one, anyone on the network path can
  read the token. Request signing would not fix that: over plain HTTP an
  attacker who can change traffic can also change the page's script.
- The link is printed in the terminal; keep it off the projector.
- A link holder can move the camera as much as everyone else; there is no
  per-person control or rate limit.

## Audit

An independent review (2026-11-27) found no authentication bypass and no
path to USB requests beyond pan/tilt/zoom. Its availability and hygiene
findings were all fixed:

| finding | fix |
|---|---|
| Tunnel connections served by an untimed `http.Server` (slowloris via public URL) | tunnel channels are proxied to the single hardened local server; channel cap 64 |
| Only header timeout set; idle keep-alives unbounded | read/write/idle timeouts, header size cap |
| `--tunnel none` exposes the token on the LAN | documented: plain HTTP is meant for use behind an HTTPS reverse proxy |
| A holder could fill all stream slots and lock others out | streaming replaced by bounded long-polling; viewers capped with oldest eviction |
| SSH keepalive/handshake could hang forever | handshake deadline, keepalive with timeout |
| Child-process pipes stopped being drained after a long line | pipes drained after scanning |
| `--token` accepted weak values | minimum 22 characters |
| Non-atomic preset writes; corrupt file blocked startup | temp file + rename; corrupt file ignored with a log line |
| Provider/device strings printed raw | address validated against the provider's domains; camera name printed quoted |
| cgo/COM hardening (null terminator, length clamp, nil BSTR) | added |
| CSP allowed `'unsafe-inline'` scripts | script pinned by hash |

Found during testing and fixed: the cloudflared URL was read from a reused
scanner buffer (garbled link), and links were announced before their DNS
record existed (resolvers then cache "not found").
