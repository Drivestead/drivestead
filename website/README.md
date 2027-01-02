# drivestead.app website

A static page and a privacy notice: hand-written HTML and CSS, no cookies, and
three small scripts: one asks about analytics, one opens the quick start pop-up
and one copies its commands. Nothing is requested from anyone
else unless the visitor accepts. It can run on Cloudflare Pages or in its own
small Caddy container.

## On Cloudflare Pages

Connect the repository as a **Pages** project with these settings:

| Setting | Value |
|---|---|
| Production branch | `website` |
| Framework preset | None |
| Root directory | `website` |
| Build command | `sh version.sh public` |
| Build output directory | `public` |
| Preview branches | None |

The site changes only when the `website` branch moves forward to `main`. Move it
after a release is published, because the quick start downloads from its tag.

`public/_headers` sets the security headers. When you change one, change
`Caddyfile` too. Leave **Web Analytics** off in the Pages project: it writes the
script into the pages, which would ignore the visitor's choice.

Pages redirects `/privacy.html` to `/privacy`; links to either work.

## In a container

```sh
docker compose up -d --build      # serves on 127.0.0.1:8081
```

Put your reverse proxy in front for HTTPS. If the proxy is Caddy on the same
host:

```caddyfile
www.drivestead.app {
	redir https://drivestead.app{uri} permanent
}

drivestead.app {
	reverse_proxy 127.0.0.1:8081
}
```

A proxy running in its own container should instead join a shared Docker
network and point at `website:8080`.

## Analytics, consent and privacy

`public/consent.js` adds Cloudflare Web Analytics only after the visitor
accepts. Global Privacy Control and Do Not Track count as a refusal.

If the site is behind Cloudflare:

- In Web Analytics, set the site to **Enable with JS Snippet installation**, and
  keep the token in `consent.js` matching the snippet. Automatic injection would
  ignore the visitor's choice.
- Turn off **Network Error Logging** and **Email Obfuscation** for the zone.
  The privacy notice assumes they are off.
- Turn off the reverse proxy's access log for this site. The notice says the
  server keeps no log of visits.

The notice in `public/privacy.html` describes this particular deployment. If you
run your own copy of this site, rewrite it.

## Testing

With the site running on port 8081:

```sh
cd test && npm ci && npx playwright install chromium && npm test
```

The tests block all outside traffic, check what the pages try to request, and cover keyboard use, announcements, zoom and forced colors.

## Caching

Both builds add a content hash to each asset address (`version.sh`), so a deploy
needs no cache purge. Edit the files in `public/` as usual.

## Editing

The pages are in `public/`. The Content Security Policy in `Caddyfile` and
`_headers` blocks inline styles and scripts, and any other site except
Cloudflare's analytics.

The images in `public/shots/` are screenshots of a local instance filled with
made-up data, in light and dark. Never use screenshots of a real instance.
