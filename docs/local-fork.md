# Local-only recorder for Docker / Unraid

This branch is based on upstream v0.0.38, including the browser playback and
Chaturbate CDN TLS fixes. It does not register with VodLabs, load a cloud
identity, connect to cloud NATS, run shared scraping, send heartbeat/status/lag
requests, start account linking or Sharing, or initialize Sentry. Cloud HTTP
and signed operations reject requests. Upstream binary update checks and
downloads are disabled; update the Docker image through Unraid instead.

The recorder checks only configured YouTube, Twitch, Kick and Chaturbate
channels locally. Chaturbate is queried directly; the other three platforms
use the bundled, pinned yt-dlp. Platform websites and media CDNs still receive
the requests necessary to check and record those channels. Browser scripts,
media and network requests are same-origin; Chaturbate avatars are fetched on
the recorder and served as inline data. Builds download dependencies; the
running container does not download tools.

Chaturbate's local check obtains a fresh master playlist URL without opening
it: the token is single-use, and enumerating formats with yt-dlp consumes it.
The HLS writer must be the first consumer, and must see the master to join
separate audio and video. Both the platform API and guarded CDN downloads
use browser TLS without Accept-Encoding. Recording retains private-address
guards, certificate verification and the user's configured proxy. Failed
local checks are retried locally, without falling back to VodLabs.

Chaturbate cookies can be pasted in Accounts and remain encrypted in `/config`.
They are scoped to Chaturbate during its local status request and never sent to VodLabs or
arbitrary media hosts. Public rooms can be recorded without cookies. This
fork does not bypass private shows, passwords or platform access restrictions.

## Unraid

Use `ghcr.io/dariuszim/recorder-local:local-only` (also published as `latest`).
Retain your current `/config`, `/cache`, `/recordings`, port and UID/GID mounts.
Change only the Repository field if coming from the original upstream image.
Then apply and use Docker -> Check for Updates -> Update for later changes.
For this user's installation the container name is `vodrecorder-local` when
using the earlier fork; the upstream container may have a different name.
The name does not affect the image or persisted configuration.

Supported channel URLs are the normal channel pages on youtube.com,
twitch.tv, kick.com and chaturbate.com. Existing supported streamers and
recordings are retained. Other platforms are not implemented in the local
extractor. Idle channels are polled about once per minute; large lists are
paced and extraction is limited to two concurrent processes.

## Diagnostics and verification

Recording errors are in `session.log` inside each recording's directory,
not necessarily in Docker's main log. A healthy online check alone does not
confirm that CDN playlists or segments can be downloaded.

Focused tests cover cloud-free startup/subscriptions/retries, Chaturbate
cookies and extraction, the extractor-to-HLS recording path, browser TLS
and private-address rejection, disabled reporting/updates and playback CSP.
The image workflow checks the daemon CLI, yt-dlp and Bun execute successfully.


## Archive player and individual files (local.2)

Selecting a recording in Archive opens a full-width player above the browsable
recording list. Playback starts muted; sound can be enabled in the player. It retains the existing combined HLS timeline and chapters,
with buttons to start from any remaining part. Info & files opens the recording
information panel; each part has a Delete button and a permanent-delete
confirmation naming that file. Deleting a part stops that recording's player
and refreshes the archive, duration and size. Other parts keep their names.

Part deletion is refused for busy recordings, protected recordings and
read-only scan folders. Remove protection first if needed. The last remaining
file is removed with the existing whole-recording Delete command. Only indexed
regular media files can be deleted; paths, sidecars and symlinks are refused.
