# Data and network use in this local fork

See [the local runtime privacy description](local-fork.md#what-runs-locally).

The original cloud-service policy does not describe this fork. This fork does
not register with VodLabs, subscribe to cloud status, perform shared checks,
link accounts, publish the archive or initialize Sentry. Runtime updates from
upstream are disabled. Channel checks use local yt-dlp and recordings are
fetched directly from platform CDNs. These platform requests necessarily reveal
your IP and the requested channel to the platform.

Configuration, channel lists, recordings, logs and processing jobs stay on the
NAS. Access to the web panel remains authenticated. The browser does not load
remote avatar images. Links to external documentation inherited from upstream
are ordinary links, followed only when clicked.

Chaturbate cookies pasted in Accounts are stored encrypted under `/config`.
The local extractor receives only Chaturbate-domain cookies, HTTPS-only, via
a Linux memory-backed jar. They are never uploaded to VodLabs or included in
logs, status responses or arbitrary CDN requests. Avatar downloads use no
cookies and only the fixed Chaturbate thumbnail CDN. Resized JPEGs are cached
under `/cache/avatars` and sent to the browser as local inline images.
