# Recorder Local

Personal Docker / Unraid fork of [VodLabs Recorder](https://github.com/vodlabs-io/recorder).

- Local checks for **YouTube, Twitch, Kick and Chaturbate**, using bundled yt-dlp.
- Recordings, channel list, settings and logs stay on your NAS.
- No VodLabs registration, cloud connection, shared checks, account linking,
  Sharing, Sentry reports or automatic upstream binary updates.
- Web playback allows the local blob URLs needed by HLS and preview tracks.
- Chaturbate avatars are cached locally; optional Chaturbate cookies stay
  encrypted and are used only for local, domain-scoped platform requests.

The recorder connects directly to the platforms and their media CDNs to check
and download streams. It does not work without those connections. Initial
support covers **muxed HLS broadcasts**. Optional cookie login is supported
for Chaturbate; other platforms currently use public streams. DRM and separate
DASH video/audio are outside this version. Extractor
support can change when a platform changes its site.

## Run your own image

```sh
docker compose pull
docker compose up -d
docker compose exec recorder vod web url
```

Open the sign-in link using your NAS address instead of localhost.
The Compose file uses this fork's published image:
`ghcr.io/dariuszim/recorder-local:latest`.

For Unraid, edit your existing `vodrecorder-local` container once and set its
Repository to that image. After changes pass GitHub Actions, use Unraid's
**Check for Updates → Update**. Configuration and recording mounts are kept.
See [updating through GitHub and Unraid](docs/unraid-updates.md).

For a local source build, run
`docker compose -f compose.yaml -f compose.build.yaml up -d --build`.

See [Unraid setup, privacy and limitations](docs/local-fork.md) and the
[planned recording editor](docs/recording-editor-plan.md).

## Development

```sh
bun install --frozen-lockfile --ignore-scripts
bun run web:build
./scripts/build.sh
go vet ./...
go test ./...
bun test
```

For running outside Docker, install yt-dlp and Bun on PATH as well. The Docker
image bundles pinned versions and downloads nothing at runtime except the
requested platform pages and streams. Rebuild the image to update dependencies.

The Go module path retains the upstream name to keep imports and history intact.
Desktop packaging is retained from upstream but is **not the supported target**
of this fork; its launcher/updater needs a separate review before distribution.
Older upstream documentation in `docs/` describes the original cloud service;
[local-fork.md](docs/local-fork.md) describes this fork's runtime behavior.

## License and attribution

Original recorder code: VodLabs, [PolyForm Noncommercial 1.0.0](LICENSE).
See [LICENSING.md](LICENSING.md), [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)
and [additional bundled tool notices](docs/local-third-party/).
