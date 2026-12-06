# Local fork: Docker and Unraid

## What runs locally

The daemon serves its own web interface on port 8080, checks your channels
locally with yt-dlp, records directly from platform CDNs and processes video
with the embedded FFmpeg. It polls idle channels about once a minute, subject
to the per-platform request budget and a limit of two concurrent extractors.
Large channel lists take longer to cycle through.

Production startup bypasses cloud credentials, registration, heartbeat, remote
NATS and remote scraping entirely. The cloud client's HTTP transport refuses
requests. Cloud NATS connection and signed API methods reject calls too.
Account linking and Sharing controllers are never started. Sentry initialization
is disabled, including DSN environment overrides. Automatic binary downloads
and update checks reject calls, and `vod doctor` skips cloud/update probes.
The browser's CSP permits local media and blob URLs but blocks external
image, script and network loads. Chaturbate avatars are downloaded by the
NAS from the platform's thumbnail CDN, resized to small JPEGs, cached under
`/cache/avatars` and delivered as inline images through authenticated local
state. The browser never contacts that CDN. Existing external avatar URLs
remain blocked. Explicit external links in the inherited About screen open websites
only when clicked.

This means no third-party task queue can use your connection for shared checks.
Your selected streaming platform necessarily sees your IP and requests for its
channels. Platforms/CDNs are the only intended runtime internet traffic.
DNS and any proxy/VPN configured by the host retain their normal role.
Image builds fetch dependencies from their upstream repositories.

## Install and update from GitHub

The preferred image is `ghcr.io/dariuszim/recorder-local:latest`, built and
published by this fork's GitHub Actions after all checks pass. Both linux/amd64
and linux/arm64 are published. Use Unraid's Repository field to select it,
then Check for Updates → Update to install subsequent versions without a
terminal. See [the step-by-step guide](unraid-updates.md).

The runtime still has cloud access and automatic binary replacement disabled;
Unraid updates the container image and retains its persistent mounts.

## Build and run on Unraid

Use a new config directory for the first run; do not overwrite the original
installation's appdata. Build the image from the `local-unraid` branch:

```sh
git clone --branch local-unraid https://github.com/dariuszim/recorder.git
cd recorder
docker build -t recorder-local:latest .
mkdir -p /mnt/user/appdata/recorder-local /mnt/user/recordings/recorder-local
chown -R 99:100 /mnt/user/appdata/recorder-local /mnt/user/recordings/recorder-local
docker run -d --name recorder-local --restart unless-stopped \
  --user 99:100 --read-only --cap-drop ALL \
  --security-opt no-new-privileges --stop-timeout 120 \
  -p 8080:8080 -e TZ=Europe/Warsaw \
  -v /mnt/user/appdata/recorder-local:/config \
  -v /mnt/user/recordings/recorder-local:/recordings \
  -v recorder-local-cache:/cache \
  recorder-local:latest
docker exec recorder-local vod web url
```

Set the recordings host path to your actual share. `/cache` needs writable
space for processing and yt-dlp's bundled Python extraction; do not mount it
with `noexec`. `--user 99:100` is the usual Unraid nobody:users mapping; use your
own values if your shares have different ownership. Choose another host port
if 8080 is occupied. No Docker socket, host networking, privileged mode or
additional exposed NATS port is required. Keep access within your LAN/VPN.

In Unraid's Add Container screen use repository `recorder-local:latest`, bridge
network, WebUI `http://[IP]:[PORT:8080]`, port 8080, the three mounts above and
extra parameters `--user 99:100 --read-only --cap-drop ALL --security-opt
no-new-privileges --stop-timeout 120`.

Alternatively, use this repository's `compose.yaml` for the published image.
Set PUID=99 and PGID=100 in `.env`, use absolute share paths for the two bind
mounts, and run `docker compose pull && docker compose up -d`. The host port
defaults to 18080; set WEB_PORT to change it. For a source build, add
`-f compose.yaml -f compose.build.yaml` and use `up -d --build`. Named cache volumes are writable for arbitrary
UIDs. The upstream daemon's authentication and Range requests are retained.

## Importing the prepared image

The local build also produces `out/recorder-local-unraid.tar.gz` for x86_64.
Copy it to Unraid, then import and tag it:

```sh
docker load -i recorder-local-unraid.tar.gz
docker tag recorder-local:unraid recorder-local:latest
```

Then use the same container settings above. The archive is a local build
artifact and is not committed to GitHub. Verify it against the accompanying
`.sha256` file after transfer.

## Adding channels

Paste the channel's HTTPS URL in the Web UI:

- `https://www.youtube.com/@handle` (also `/channel/UC…`, `/watch?v=…`)
- `https://www.twitch.tv/username`
- `https://kick.com/username`
- `https://chaturbate.com/username/`

Syntax is resolved on the NAS without contacting VodLabs. An offline channel
can be added; existence is checked by the next local poll. YouTube channel and
video IDs are stored in a reversible lowercase hex form to preserve their
case through the original case-insensitive keys. Prefer @handle URLs for
readable channel names and correct links in the inherited UI.

YouTube, Twitch and Kick currently use public streams. Chaturbate supports a
locally stored login: open **Accounts → Chaturbate → Add cookies** and paste
the Cookie request header from your own signed-in Chaturbate browser tab.
A `sessionid` cookie is required. The recorder stores the login encrypted in
`/config`; values are never exposed in status responses or logs. For checks,
it gives yt-dlp a domain-scoped, HTTPS-only Netscape jar in Linux anonymous
memory (`memfd`), never a plaintext disk file or command-line cookie value.
Removing the login makes subsequent checks signed out. Re-paste a fresh header
when the session expires. This does not bypass restrictions or grant access
beyond what that Chaturbate account can watch.

Avatars use no cookies. Their cached copies can also appear for offline
channels; an unavailable thumbnail keeps the previous cached image. Requests
are limited to Chaturbate's fixed thumbnail CDN and never to an arbitrary URL.
Cookie-backed extraction requires Linux/Docker; other development platforms
continue to support signed-out checks.

A platform's CAPTCHA,
IP restriction or bot challenge can still prevent recording. An extraction
failure remains an error; it is not silently treated as an offline broadcast.
Update yt-dlp by changing its pinned release and hashes in Dockerfile and
rebuilding. YouTube JavaScript challenges use bundled Bun and EJS; fetching
remote yt-dlp components is explicitly disabled.

## Playback

HLS MediaSource, its worker and thumbnail/chapter tracks use blob URLs. The
original web CSP blocked these. This fork allows `blob:` for local media,
images and workers while keeping `connect-src 'self'`. Recordings remain
behind the original sign-in and indexed-file checks.

Playback still requires a codec your browser supports. H.264/AAC MP4 is the
most portable choice. The change does not add a universal HEVC decoder or
transcode every recording on demand.

## Verification

The new regression tests cover CSP, local identity parsing, HLS extraction,
offline/error separation and cloud-free startup/subscription. Existing
recording, API and web media tests remain in the suite. Docker smoke tests run
the container read-only with dropped capabilities and an arbitrary UID.
Live recording should additionally be tried with your own selected channels
on each platform from the Unraid host: platform anti-bot rules depend on IP.
