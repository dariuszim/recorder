# Local fork override

This checkout targets Docker/Unraid with local yt-dlp checks for YouTube,
Twitch, Kick and Chaturbate. Read docs/local-fork.md. Do not re-enable cloud
registration, heartbeat, shared checks, account linking, Sharing, telemetry or
upstream binary updates. Build the Web UI before Go. Changes to platform
extraction need fixture tests and must preserve local-only operation.
The recording editor is planned in docs/recording-editor-plan.md, not yet built.

The original upstream notes below concern its cloud-connected application.

# VodLabs Recorder

**Using the recorder to record a stream?** Read
[docs/agents.md](docs/agents.md). In short: install a release, then run

```sh
curl -fsSL https://vodlabs.io/install.sh | sh
vod platforms --json
vod record --once --wait 30m --duration 1h --json <url>
```

Don't build this repository to record something. A plain `go build`, a source
archive or a shallow clone has no version number, and the VodLabs service refuses
those builds.

**Changing the code?** Read [CONTRIBUTING.md](CONTRIBUTING.md). Run
`./scripts/build.sh` from a full clone, so the build carries the last release's
version.
