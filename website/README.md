# drivestead.app website

One static page: hand-written HTML and CSS, no JavaScript, no cookies and no
third-party requests. Caddy serves it from its own small container.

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

## Editing

The page is `public/index.html` and `public/styles.css`. The Content Security
Policy in `Caddyfile` blocks inline styles, scripts and anything from another
site.

The images in `public/shots/` are screenshots of a local instance filled with
made-up data, in light and dark. Never use screenshots of a real instance.
