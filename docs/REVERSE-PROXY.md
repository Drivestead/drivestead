# Running Drivestead behind a reverse proxy

Drivestead speaks plain HTTP on port 8080 and expects a reverse proxy to terminate TLS. This guide covers Caddy, nginx, Nginx Proxy Manager, SWAG, Traefik, Cloudflare Tunnel and Cloudflare's proxied DNS. Example files are in [`deploy/reverse-proxy/`](../deploy/reverse-proxy/).

## The three settings that matter

| Variable | Value |
|---|---|
| `DRIVESTEAD_BASE_URL` | The URL people type, such as `https://drivestead.example.com` (include any sub-path). Every link, redirect, cookie, CSRF check and SSO callback is built from it. |
| `DRIVESTEAD_TRUSTED_PROXIES` | The address or network of the proxy that connects to Drivestead. Only these peers may tell the app the visitor's IP. |
| `DRIVESTEAD_CLIENT_IP_HEADER` | Leave unset. It defaults to `X-Forwarded-For`, which works with every setup below. |

Drivestead never reads `X-Forwarded-Proto` or `X-Forwarded-Host`, so a proxy doesn't need to set them and nobody can steer links with them.

**Find your proxy's network:** `docker network inspect <network> --format '{{(index .IPAM.Config 0).Subnet}}'`. If the proxy runs on the host and Drivestead publishes `127.0.0.1:8080`, the app usually sees the Docker bridge gateway, so open **Admin → Reverse Proxy** to see the address.

Never publish port 8080 to the internet, and only list addresses you control. Anyone who can reach the app from a trusted address can claim to be any visitor, so list one network or address rather than a whole private range. Best is a Docker network that only the proxy and Drivestead share.

Don't leave the list empty behind a proxy either: every visitor then seems to come from the proxy, and one person's failed sign-ins can block everyone.

### Check your setup

Sign in as an admin and open **Admin → Reverse Proxy**. It shows the IP the app sees for you, where it came from, the headers that arrived and any warnings. "Your IP" should be your own address, not the proxy's. This matters because lockouts, rate limits and the audit log all use it.

For the ports to open on your firewall, and which feature needs which, see [Network requirements](SETUP.md#network-requirements).

## Rules for any proxy

- **Don't add security headers.** Drivestead sends its own Content-Security-Policy, HSTS, X-Frame-Options and others. A second copy can conflict and break the app.
- **Allow large uploads.** Photos and receipts are up to 25 MB (`DRIVESTEAD_MAX_UPLOAD_MB`). Restore files can be several GB.
- **Allow long requests** on `/api/admin/restore` and `/api/admin/backup`.
- **No websockets or server-sent events** are used.
- **Don't cache.** Drivestead sends its own cache headers. Never add a rule that overrides them, or one user's data could be shown to another.

## Caddy

File: [`deploy/reverse-proxy/caddy/Caddyfile`](../deploy/reverse-proxy/caddy/Caddyfile)

Caddy's defaults already fit: automatic HTTPS, no body limit and no short timeouts. Caddy replaces any `X-Forwarded-For` a visitor sends, so visitors can't spoof it. If Caddy itself sits behind Cloudflare or another proxy, set `trusted_proxies` and `trusted_proxies_strict` (commented in the file).

## nginx

File: [`deploy/reverse-proxy/nginx/drivestead.conf`](../deploy/reverse-proxy/nginx/drivestead.conf)

Replace the domain and certificate paths. nginx's default 1 MB body limit breaks photo uploads, so the file sets `client_max_body_size 0` and streams restores. To serve under a sub-path, set `DRIVESTEAD_BASE_URL` to include it, proxy that path without stripping it, and add it to the two `/api/admin/...` locations.

## Nginx Proxy Manager

1. Put NPM and Drivestead on a shared Docker network, with no published port on Drivestead.
2. Add a Proxy Host: scheme `http`, forward host `drivestead`, port `8080`, **Block common exploits** on, websockets off. On the SSL tab turn on **Force SSL** and **HTTP/2**. Leave NPM's **HSTS** off, because Drivestead already sends it.
3. Paste [`advanced.conf`](../deploy/reverse-proxy/nginx-proxy-manager/advanced.conf) into the **Advanced** tab.

**Don't skip the `set_real_ip_from` line.** By default NPM takes the visitor's address from an `X-Real-IP` header sent by any private (LAN or VPN) address. Without that line, a device on your network can pick its own IP, which gets around the per-IP lockout and puts false addresses in the audit log. In testing, a spoofed `6.6.6.6` reached Drivestead this way.

## SWAG

File: [`deploy/reverse-proxy/swag/drivestead.subdomain.conf`](../deploy/reverse-proxy/swag/drivestead.subdomain.conf)

Copy it to `/config/nginx/proxy-confs/`, name the app container `drivestead`, put both on the same network and restart SWAG. Leave the commented `add_header` lines in `ssl.conf` commented.

## Traefik

File: [`deploy/reverse-proxy/traefik/compose.yaml`](../deploy/reverse-proxy/traefik/compose.yaml)

Traefik v3 allows 60 seconds to receive a whole request, which cuts off large restores, so the example raises `readTimeout` on the HTTPS entrypoint. Traefik strips `X-Forwarded-*` from visitors by default. Set `forwardedHeaders.trustedIPs` only when another proxy is in front of it. The example mounts the Docker socket, which is root-equivalent; a socket proxy limits that.

## Cloudflare

Both options send your traffic through Cloudflare, which decrypts it. Cloudflare can see everything, including passwords, sign-in codes and backup files. If that isn't acceptable, keep the DNS record unproxied (grey cloud).

| | Cloudflare Tunnel | Proxied DNS (orange cloud) |
|---|---|---|
| Open inbound ports | None | 80 and 443 |
| IP list to maintain | No | Yes |
| Can someone skip Cloudflare? | No | Yes, if they find your server's IP |
| Recommended | **Yes** | Only if you can't use a tunnel |

### Settings for either option

- **SSL/TLS mode: Full (strict)** for orange cloud. [Flexible mode](https://developers.cloudflare.com/ssl/origin-configuration/ssl-modes/flexible/) sends traffic to your server unencrypted and causes redirect loops.
- **Turn off Rocket Loader and Web Analytics auto-injection.** They add scripts that Drivestead's Content-Security-Policy [blocks](https://developers.cloudflare.com/fundamentals/reference/policies-compliances/content-security-policies/). Don't loosen the policy to allow them.
- **No "Cache Everything" rules or edge TTL overrides.**
- **Upload limit:** 100 MB on Free and Pro, 200 MB on Business ([details](https://developers.cloudflare.com/support/troubleshooting/http-status-codes/4xx-client-error/error-413)). Photos are fine. To restore a larger backup, use **Admin → Backup** on a backup already on the server, reach the app over LAN, VPN or an SSH tunnel, or use `drivestead restore` on the server.
- **Timeouts:** Cloudflare gives up after [125 seconds](https://developers.cloudflare.com/fundamentals/reference/connection-limits/) without a response (error 524). A restore that takes longer to verify may show this error even though it continues.

### Cloudflare Tunnel

File: [`deploy/reverse-proxy/cloudflare-tunnel/compose.yaml`](../deploy/reverse-proxy/cloudflare-tunnel/compose.yaml)

1. In the Zero Trust dashboard, create a tunnel (**Networks → Tunnels**) and save its token to a file named `tunnel-token` next to the compose file, readable only by you.
2. Add a public hostname: your domain, service type **HTTP**, URL `drivestead:8080`.
3. Set `DRIVESTEAD_BASE_URL`, then `docker compose up -d`.

The example gives `cloudflared` a fixed address and lists only that in `DRIVESTEAD_TRUSTED_PROXIES`. `cloudflared` appends the visitor to `X-Forwarded-For`, so the default header works. The app's network has no internet access. If you use email, SSO or cloud backups, attach it to a network that does.

If you run `cloudflared` in front of Caddy, Traefik or nginx instead, make that proxy trust `cloudflared` (Caddy `trusted_proxies`, Traefik `forwardedHeaders.trustedIPs`; nginx needs nothing) and list both the proxy and `cloudflared` in `DRIVESTEAD_TRUSTED_PROXIES`.

### Proxied DNS (orange cloud)

Your server then receives connections from Cloudflare's addresses, so both the proxy and Drivestead need to know which addresses those are. Copy the current ranges from **<https://www.cloudflare.com/ips/>**. Drivestead doesn't ship a copy, because Cloudflare can change them.

- **Caddy:** add the ranges to `trusted_proxies` and enable `trusted_proxies_strict`.
- **Traefik:** add them to `forwardedHeaders.trustedIPs`.
- **nginx, SWAG:** no proxy change.
- **Nginx Proxy Manager:** follow the Cloudflare comment in `advanced.conf`. Drivestead then only needs NPM's address.
- **Drivestead** (all except NPM): add the ranges to `DRIVESTEAD_TRUSTED_PROXIES` next to your proxy's address.

Check **Admin → Reverse Proxy** afterwards, and check it again if Cloudflare changes its list. A missing range shows a Cloudflare address as your IP, which makes visitors share lockouts. It doesn't let anyone spoof an address.

**Trade-off:** these ranges are shared by every Cloudflare customer, so trusting them isn't authentication. Someone who finds your server's IP can connect through their own Cloudflare account and claim any address. That affects lockouts and the audit log, not passwords or MFA. To close this, firewall ports 80 and 443 to Cloudflare's ranges and turn on [Authenticated Origin Pulls](https://developers.cloudflare.com/ssl/origin-configuration/authenticated-origin-pull/), or use a tunnel.

## `DRIVESTEAD_CLIENT_IP_HEADER`

Set it to `CF-Connecting-IP` or `X-Real-IP` only if your proxy replaces `X-Forwarded-For` and can't be told to append. The app reads that header only from a trusted proxy, and falls back to `X-Forwarded-For` if it's missing.

**Use it only if every request reaches the app through something that sets the header.** A trusted proxy that passes it through unchanged lets visitors choose their own IP. For example, `CF-Connecting-IP` is unsafe if LAN users reach the same proxy without going through Cloudflare.

## Testing the examples

`deploy/reverse-proxy/test/run.sh` starts each example in Docker in front of the app and checks client IP with spoofed headers, a single CSP and HSTS header, a 40 MB upload and the HTTPS redirect. It repeats the IP checks behind a simulated Cloudflare edge.

What it doesn't cover:

- Nginx Proxy Manager and SWAG are reproduced in plain nginx from their published config files, not run as their full images.
- Cloudflare and `cloudflared` are simulated. No real Cloudflare account was used.
- Real certificate issuance and very large or very slow restores aren't tested.
