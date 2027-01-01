# Setup and operations

This guide covers deploying Drivestead with Docker. It includes deployment through [Dockhand](https://github.com/Finsys/dockhand), configuration, running behind Nginx Proxy Manager, email, single sign-on, backups, upgrades and the admin command line.

## Contents

1. [Requirements](#requirements)
2. [Network requirements](#network-requirements)
3. [Deploy with Dockhand](#deploy-with-dockhand)
4. [Deploy with plain Docker Compose](#deploy-with-plain-docker-compose)
5. [First run](#first-run)
6. [Reverse proxy (Nginx Proxy Manager)](#reverse-proxy-nginx-proxy-manager)
7. [Configuration reference](#configuration-reference)
8. [Email (SMTP)](#email-smtp)
9. [Single sign-on](#single-sign-on)
10. [Backups and restore](#backups-and-restore)
11. [Upgrading](#upgrading)
12. [Admin command line](#admin-command-line)
13. [Testing checklist](#testing-checklist)
14. [Troubleshooting](#troubleshooting)

## Requirements

- A Docker host on amd64 or arm64, running Docker Engine 24+ with the Compose plugin.
- About 64 MB of RAM at idle. The compose file caps the container at 512 MB.
- For real use, a reverse proxy that terminates TLS, such as Nginx Proxy Manager, Traefik or Caddy. The app speaks plain HTTP on port 8080 inside the container.

## Network requirements

What to open on the firewall in front of your server, and what each port is for. All of it is TCP unless it says otherwise. "Out" means a connection your server starts; replies don't need a rule of their own.

**Drivestead makes no outbound connections unless you turn on email, push notifications, cloud copies, single sign-on or the new version check.** It has no telemetry or map and font downloads. The rows that need the internet without those features belong to the reverse proxy and to installing the app.

### Always required

| Direction | Port | From → to | For |
|---|---|---|---|
| In | 443 | Your users → reverse proxy | The app, over HTTPS. With a Cloudflare Tunnel, nothing is opened inbound; see below. |
| Internal | 8080, plain HTTP | Reverse proxy → Drivestead | The proxy handing requests to the app. **Never open this to the internet.** Use a shared Docker network or `127.0.0.1`. |

The proxy also needs a certificate. If it gets one from Let's Encrypt by itself:

| Direction | Port | From → to | For |
|---|---|---|---|
| In | 80 | Internet → reverse proxy | The HTTP-01 check, and sending `http://` visitors to HTTPS. Let's Encrypt [recommends keeping it open](https://letsencrypt.org/docs/allow-port-80/). Not needed with the DNS-01 check, or TLS-ALPN-01, which uses 443. |
| Out | 443 | Reverse proxy → the certificate authority (and your DNS provider with DNS-01) | Getting and renewing the certificate. |
| Out | 53, UDP and TCP | Reverse proxy → your DNS resolver | Finding the certificate authority. |

Behind Cloudflare's proxied DNS (orange cloud), allow 80 and 443 in from [Cloudflare's ranges](https://www.cloudflare.com/ips/) only. If the proxy offers HTTP/3, it uses UDP 443. That is optional, and browsers fall back to TCP.

**With a Cloudflare Tunnel** no inbound port is needed at all, and Cloudflare handles the visitors' certificate. Instead, `cloudflared` needs:

| Direction | Port | From → to | For |
|---|---|---|---|
| Out | 7844, UDP (QUIC) or TCP (HTTP/2) | `cloudflared` → `region1.v2.argotunnel.com`, `region2.v2.argotunnel.com` | The tunnel. Cloudflare keeps the [full list](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/tunnel-with-firewall/). |
| Out | 53, UDP and TCP | `cloudflared` → your DNS resolver | Finding those hosts. |

### Inbound, for hosted AI apps

Only for [sign-in for cloud apps](AI-ASSISTANTS.md#sign-in-for-cloud-apps). No new port: the same 443 to the reverse proxy. The difference is who must get through, so allow these paths past any country rule, bot check or login page in front of the app.

| Path | Called by |
|---|---|
| `/mcp` | The AI provider's servers |
| `/.well-known/oauth-protected-resource/mcp`, `/.well-known/oauth-authorization-server` | The AI provider's servers |
| `/oauth/register`, `/oauth/token`, `/oauth/revoke` | The AI provider's servers |
| `/oauth/authorize`, `/connect` | Your own browser |

With a sub-path, the paths follow it, and `/.well-known/oauth-authorization-server/<sub-path>` at the root of the host must reach the app too.

If you make an exception in a firewall or CDN rule, allow exactly the paths above, not wildcards or "starts with" matches. Anthropic publishes the addresses Claude connects from ([IP addresses](https://platform.claude.com/docs/en/api/ip-addresses): `160.79.104.0/21` and `153.61.208.0/20` when last checked); OpenAI publishes ChatGPT's as well. Apps that take a key and run on your own network need none of this. Sign-in adds **no outbound connection**: Drivestead never fetches anything from an app.

### Only for the features you use

Each of these connections is made by the Drivestead container.

| Feature | Direction | Port | To | Notes |
|---|---|---|---|---|
| Any feature below | Out | 53, UDP and TCP | Your DNS resolver | Not needed if you only use IP addresses or relays on the same Docker network. |
| [Email](#email-smtp) | Out | 587 (STARTTLS) or 465 (TLS) | Your mail provider's SMTP host | The port you enter under **Admin → Email (SMTP)**. Covers sign-in codes, reminders, reports and security emails. |
| [Push notifications](#push-notifications) | Out | 443 | `fcm.googleapis.com`, `jmt*.google.com` (Chrome, Android), `*.push.apple.com` (Safari, iPhone), `*.push.services.mozilla.com` (Firefox), `*.notify.windows.com` (Edge) | Only the ones for the browsers your users turn on. |
| [New version check](#new-version-check) | Out | 443 | `api.github.com` | Off unless an admin turns it on. The server asks once a day. |
| [Cloud copies of backups](#cloud-copies-s3-compatible-storage) | Out | 443, or the port in the endpoint | Your storage provider's S3 endpoint, such as `s3.<region>.backblazeb2.com` | One host name per provider: the bucket name is in the path, not in front of the host. TLS only. |
| [OpenID Connect sign-in](#openid-connect-authentik-keycloak-authelia-entra-id) | Out | 443, or the port in the issuer address | Your identity provider | Reads its settings and keys, and exchanges the sign-in code. |
| [SAML sign-in](#saml-20) | Out | 443, or the port in the metadata address | Your identity provider | Only with `DRIVESTEAD_SAML_IDP_METADATA_URL`. With `DRIVESTEAD_SAML_IDP_METADATA_PATH` there is no outbound connection. |

Single sign-on needs nothing extra inbound: the provider answers through the user's browser, which has to reach both the provider and Drivestead. Everything else, including passkeys, authenticator-app codes, imports, exports, PDFs and local backups, needs no network access.

If the container isn't allowed out, [push](#push-notifications) and [cloud copies](#cloud-copies-s3-compatible-storage) can each go through a small relay. Email can use any SMTP relay on your network.

### Only while installing or updating

These are made by the Docker host, not by the app.

| Task | Direction | Port | To |
|---|---|---|---|
| Pull the published image | Out | 443 | Docker Hub: `registry-1.docker.io`, `auth.docker.io` and the download hosts it names. For the copy on GitHub: `ghcr.io`, `pkg-containers.githubusercontent.com` |
| Build the image yourself | Out | 443 | `github.com`, Docker Hub (`registry-1.docker.io`, `auth.docker.io` and the download hosts it names), `gcr.io`, the npm registry (`registry.npmjs.org`) and the Go module proxy (`proxy.golang.org`, `sum.golang.org`) |

## Deploy with Dockhand

Dockhand manages Compose "stacks". Two routes work. Route C, the published image, is the simplest.

### Route A: build the image on the host, then deploy a stack

1. **Build the image on the Docker host.** You need SSH access to the host.

   ```sh
   git clone https://github.com/Drivestead/drivestead.git
   cd drivestead
   git checkout <branch-or-tag-to-test>
   docker build --build-arg VERSION=$(git rev-parse --short HEAD) -t drivestead:local .
   ```

   The build downloads Node and Go modules, so the host needs internet access. It takes a few minutes the first time.

2. **Create the stack in Dockhand.** Click **Create** in the header and name the stack `drivestead`. Paste this compose file into the editor:

   ```yaml
   services:
     drivestead:
       image: drivestead:local
       container_name: drivestead
       restart: unless-stopped
       environment:
         DRIVESTEAD_BASE_URL: ${DRIVESTEAD_BASE_URL}
         DRIVESTEAD_TRUSTED_PROXIES: ${DRIVESTEAD_TRUSTED_PROXIES:-}
         DRIVESTEAD_CLIENT_IP_HEADER: ${DRIVESTEAD_CLIENT_IP_HEADER:-}
         DRIVESTEAD_SOURCE_URL: ${DRIVESTEAD_SOURCE_URL:-}
         TZ: ${TZ:-UTC}
       ports:
         - "${DRIVESTEAD_PUBLISH:-127.0.0.1:8080}:8080"
       volumes:
         - drivestead-data:/data
       read_only: true
       cap_drop: [ALL]
       security_opt: ["no-new-privileges:true"]
       user: "65532:65532"
       pids_limit: 256
       mem_limit: 512m
   volumes:
     drivestead-data:
   ```

3. **Add environment variables** in the stack's environment section.

   For a quick LAN test:

   | Variable | Value |
   |---|---|
   | `DRIVESTEAD_BASE_URL` | `http://localhost:8080` |
   | `DRIVESTEAD_COOKIE_SECURE` | `false` |
   | `DRIVESTEAD_PUBLISH` | `0.0.0.0:8080` |

   `DRIVESTEAD_COOKIE_SECURE` must also be listed under `environment:` in the compose file for it to reach the container.

   Plain HTTP on a LAN IP only works with `DRIVESTEAD_COOKIE_SECURE=false`. That turns off the `Secure` cookie flag, so use it only for a short test on a trusted network.

   For a real deployment behind your proxy:

   | Variable | Value |
   |---|---|
   | `DRIVESTEAD_BASE_URL` | `https://drivestead.yourdomain` |
   | `DRIVESTEAD_TRUSTED_PROXIES` | The subnet of the Docker network that Nginx Proxy Manager is on, for example `172.18.0.0/16`. See [Trusted proxies](#reverse-proxy-nginx-proxy-manager) |
   | `DRIVESTEAD_PUBLISH` | `127.0.0.1:8080`, or remove the `ports:` block if the proxy reaches the container over a shared Docker network |

4. **Click Create.** Dockhand deploys the stack. Open the container's logs in Dockhand and find the line containing `FIRST-RUN SETUP`. It holds the one-time `setup_token`.

5. Continue with [First run](#first-run).

To test a newer commit later, run `git pull && docker build ... -t drivestead:local .` on the host. Then redeploy the stack in Dockhand, or restart the container.

### Route B: deploy straight from Git

Dockhand can deploy a stack from a Git repository: **From Git** in the header.

1. Enter the repository address.
2. Set the branch.
3. Set the compose path to `compose.yaml`.
4. Add the environment variables from Route A.
5. Set `DRIVESTEAD_IMAGE=drivestead:local` so that Compose builds from the checked-out source rather than pulling.

Whether the build happens depends on how Dockhand runs Compose. If the deploy fails with a pull error for the image, use Route A.

Under **Advanced Options** you can enable auto-update on a schedule, or add a GitHub webhook to redeploy on push.

### Route C: published image

Each release publishes `drivestead/drivestead:<version>` and `:latest` on [Docker Hub](https://hub.docker.com/r/drivestead/drivestead), for amd64 and arm64.

The same image is on GitHub as `ghcr.io/drivestead/drivestead`, which also has the versions before 0.3.0. To use that copy, for example if you reach Docker Hub's [pull limit](https://docs.docker.com/docker-hub/usage/pulls/), set `DRIVESTEAD_IMAGE=ghcr.io/drivestead/drivestead:latest`.

In Dockhand, use the compose file from Route A with `image: drivestead/drivestead:latest` (or a version such as `:0.4.0`), and skip the build step. With plain Compose, use the repository's `compose.yaml`. The one in 0.3.0 and earlier pulls from GitHub unless you set `DRIVESTEAD_IMAGE=drivestead/drivestead:latest`, as the quick start does.

### Verify an image

Release images are signed with [Sigstore](https://docs.sigstore.dev/) by this repository's release workflow. With [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) 3 or newer, check a version before you run it (change both version numbers to match):

```sh
cosign verify docker.io/drivestead/drivestead:0.4.0 \
  --certificate-identity=https://github.com/Drivestead/drivestead/.github/workflows/release.yml@refs/tags/v0.4.0 \
  --certificate-oidc-issuer=https://token.actions.githubusercontent.com
```

It prints the verified claims and exits 0. The `sha256` digest it reports is the image that was checked. To run exactly that one, set `DRIVESTEAD_IMAGE=drivestead/drivestead@sha256:<digest>`.

For the copy on GitHub, run the same command with `ghcr.io/drivestead/drivestead:<version>` as the image. The identity and issuer don't change, and both registries report the same digest.

## Deploy with plain Docker Compose

```sh
cp .env.example .env    # edit DRIVESTEAD_BASE_URL and DRIVESTEAD_TRUSTED_PROXIES
docker compose pull
docker compose up -d
docker compose logs -f drivestead
```

To build from a clone of the source instead, use `docker compose up -d --build`.

## First run

1. Open `DRIVESTEAD_BASE_URL`. With no accounts, the app sends you to **Set up**.
2. Paste the setup token from the container log. Choose the admin username and a password of at least 15 characters, and add an email address if you like.

   The token proves you control the server. It stops whoever reaches the page first from claiming the admin account. It is printed once per start until an account exists.
3. To skip the token, set `DRIVESTEAD_ADMIN_USERNAME` and `DRIVESTEAD_ADMIN_PASSWORD_FILE` (a Docker secret) for the first start. Remove them afterwards; the app logs a reminder.
4. In **Settings → Security**, turn on two-factor sign-in and save your recovery codes. The **Admin** pages stay closed until you do, or until you sign in with a passkey.
5. In **Admin**:
   - Configure email under **Email (SMTP)** if you want email codes or reminders.
   - Create accounts for other people under **Users**.

## Reverse proxy (Nginx Proxy Manager)

For Caddy, nginx, SWAG, Traefik and Cloudflare, see [REVERSE-PROXY.md](REVERSE-PROXY.md).

1. **Network.** Either:
   - put the app and Nginx Proxy Manager on the same Docker network (best: no published port), or
   - publish the app on `127.0.0.1:8080` and proxy to the host.

   For a shared network, add this to the compose file and remove `ports:`:

   ```yaml
   services:
     drivestead:
       networks: [proxy]
   networks:
     proxy:
       external: true   # the network your Nginx Proxy Manager container uses
   ```

2. **Proxy Host** in Nginx Proxy Manager:

   | Setting | Value |
   |---|---|
   | Domain | `drivestead.yourdomain` |
   | Scheme | `http` |
   | Forward host / port | `drivestead` / `8080` (shared network), or the host IP / `8080` |
   | Block common exploits | On |
   | Websockets | Not needed |
   | SSL tab | Request or choose a certificate. Turn on **Force SSL** and **HTTP/2**. Drivestead sends HSTS itself |

3. **Trusted proxies.** Set `DRIVESTEAD_TRUSTED_PROXIES` to the proxy's address range, for example `172.18.0.0/16`. Find it with `docker network inspect <network> --format '{{(index .IPAM.Config 0).Subnet}}'`. If the proxy reaches the app through a published port instead, look up the address under **Admin → Reverse Proxy**.

   The app honors `X-Forwarded-For` only from these addresses. Rate limiting and the audit log then see real client IPs, and clients can't spoof them.

   - **Don't leave it empty behind a proxy.** Every visitor then seems to come from the proxy, so one person's failed sign-ins can block everyone.
   - **Don't list a whole private range** such as `172.16.0.0/12`. Any container or device on a listed address can pretend to be any visitor. Best is a Docker network that only the proxy and Drivestead share.
   - **Version 0.1.0's `.env.example` had `172.16.0.0/12`.** If you copied it, replace it with your proxy's network. A proxy outside the new range stops being trusted, so check **Admin → Reverse Proxy** afterwards: "Your IP" should be your own.

4. **Advanced tab.** Paste [`deploy/reverse-proxy/nginx-proxy-manager/advanced.conf`](../deploy/reverse-proxy/nginx-proxy-manager/advanced.conf). It allows large restores and, importantly, stops devices on your LAN from choosing the IP address Drivestead records.

5. **Sub-path.** To serve the app under a path, set `DRIVESTEAD_BASE_URL=https://example.com/drivestead/` and proxy `/drivestead/` to the app without stripping the prefix. The health endpoints stay at `/healthz` and `/readyz`.

## System page

**Admin → System** shows record totals, storage and free space, backup status, sign-in activity and app health, and can check the database for damage. It reports totals only.

## Configuration reference

All settings are environment variables. Every one also accepts a `_FILE` variant that reads the value from a file, for Docker secrets.

| Variable | Default | Purpose |
|---|---|---|
| `DRIVESTEAD_BASE_URL` | (required) | Public URL including any sub-path. Must be `https` unless the host is `localhost` or `DRIVESTEAD_COOKIE_SECURE=false`. |
| `DRIVESTEAD_TRUSTED_PROXIES` | empty | Comma-separated CIDRs of proxies allowed to report the visitor IP. |
| `DRIVESTEAD_CLIENT_IP_HEADER` | `X-Forwarded-For` | Header those proxies use: `X-Forwarded-For`, `CF-Connecting-IP` or `X-Real-IP`. See [REVERSE-PROXY.md](REVERSE-PROXY.md#drivestead_client_ip_header). |
| `DRIVESTEAD_SOURCE_URL` | the public repository | Where the **Source code** link points. Set it to your own source if you run a modified copy. |
| `DRIVESTEAD_LISTEN_ADDR` | `:8080` | Listen address inside the container. |
| `DRIVESTEAD_DATA_DIR` | `/data` | Database, uploads, encryption key and temp files. |
| `DRIVESTEAD_BACKUP_DIR` | `/backups` | Folder for scheduled and saved backups. Mount its own volume here. If the default `/backups` isn't a mounted volume, the app falls back to `/data/backups` and shows a warning. |
| `DRIVESTEAD_BACKUP_S3_PRIVATE_HOSTS` | (none) | Storage host names, comma-separated, that cloud backup copies may reach at a private address (an egress relay or a NAS). Every other storage name must resolve to a public address. |
| `DRIVESTEAD_PUSH_RELAY` | (none) | `host:port` that all web push connections go through, for a server whose app container has no internet access. See [Push notifications](#push-notifications). |
| `DRIVESTEAD_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `DRIVESTEAD_LOG_FORMAT` | `json` | `json` or `text`. |
| `DRIVESTEAD_COOKIE_SECURE` | `true` | Set `false` only for plain-HTTP testing. |
| `DRIVESTEAD_SESSION_IDLE_TIMEOUT` | `168h` | Sign out after this long without activity. |
| `DRIVESTEAD_SESSION_MAX_LIFETIME` | `720h` | Absolute session lifetime. |
| `DRIVESTEAD_REMEMBER_DEVICE` | `true` | Offer "Keep me signed in on this device" at sign-in. `false` hides it and refuses remembered devices. |
| `DRIVESTEAD_UPGRADE_BACKUP` | `true` | Make a backup before a new version changes the database, and don't upgrade without it. See [Upgrading](#upgrading). |
| `DRIVESTEAD_REQUIRE_ADMIN_2FA` | `true` | Admins need two-factor sign-in, a passkey sign-in or single sign-on to open the administration pages. `false` lets a password alone in, which is not recommended. |
| `DRIVESTEAD_DEVICE_IDLE_TIMEOUT` | `2160h` | A remembered device is forgotten after this long unused (90 days). |
| `DRIVESTEAD_DEVICE_MAX_LIFETIME` | `8760h` | A remembered device is forgotten this long after it was added, however often it is used (365 days). |
| `DRIVESTEAD_MAX_UPLOAD_MB` | `25` | Maximum photo or receipt size. |
| `DRIVESTEAD_USER_STORAGE_MB` | `2048` | Total photos, receipts and document files per vehicle owner, sharers' uploads included. `0` turns the limit off. |
| `DRIVESTEAD_MIN_FREE_MB` | `512` | Uploads are refused when they would leave less free space than this on the data volume. `0` turns it off. |
| `DRIVESTEAD_SECRET_KEY` | auto | Key for encrypting stored secrets. If unset, a random key is created in `/data/secret.key`. |
| `DRIVESTEAD_ADMIN_USERNAME`, `DRIVESTEAD_ADMIN_PASSWORD` | empty | Bootstrap admin on first start. Use the `_FILE` form for the password. |
| `DRIVESTEAD_DISABLE_PASSWORD_LOGIN` | `false` | SSO only. Keep a way back in, such as the CLI. |
| `DRIVESTEAD_OIDC_*` | empty | See [Single sign-on](#single-sign-on). |
| `DRIVESTEAD_SAML_*` | empty | See [Single sign-on](#single-sign-on). |
| `TZ` | `UTC` | Container time zone for logs. Each user's reminders use the time zone in their own settings. |

## Email (SMTP)

Email is optional. It powers verification of users' addresses, sign-in codes for users who choose email two-factor, and service reminder emails.

Configure it in **Admin → Email (SMTP)**:

| Setting | Notes |
|---|---|
| Host, port | For example `smtp.gmail.com` `587`, or an internal relay. |
| Security | **STARTTLS** (587, recommended), **TLS** (465), or **None**. Use None only for a relay on a trusted network, because messages and the password are sent unencrypted. |
| Username, password | The password is stored encrypted (AES-GCM). It is never shown again. Leave it blank to keep the current one. |
| From address | Must be an address your relay is allowed to send as. |
| Skip certificate verification | Only for a self-signed internal relay. It allows interception, so prefer a proper certificate. |

Use **Send test email** to check delivery. Reminder emails go only to verified addresses of users who turned on **Email me** under **Settings → Preferences**.

**Security emails** go to every user with a verified address and can't be turned off:

- Too many wrong passwords or two-factor codes locked the account. At most one email of each kind every 6 hours.
- The password, the two-factor method or the email address changed, by the user, an administrator or the command line. A changed address is reported to the old one.
- A device was remembered or revoked because its token was copied, or a passkey was added.

They are sent in the background, so a mail server that is slow or down doesn't hold up signing in. A failed one is not sent again, but it is in the container log, and the event is in the audit log.

## New version check

**Admin → System → New versions** can ask GitHub once a day for the latest release and show admins a banner when there is a newer one. It is off until you turn it on. The request sends nothing about your install, though GitHub sees the server's IP address. Drivestead never downloads or installs anything itself. A server that reaches the internet through a proxy can set `HTTPS_PROXY`. Builds that aren't a release show the latest release number but are never called out of date.

## Push notifications

Each person turns notifications on per device under **Settings → Preferences → Notifications**. They carry service and document reminders and other alerts, alongside email or instead of it (untick the email box). No admin setup is needed beyond the network path below; email doesn't have to be configured.

- **HTTPS is required.** On iPhone and iPad (iOS 16.4 or later) Drivestead must be added to the Home Screen and opened from there.
- **Privacy:** messages are encrypted for the browser, so the push service can't read them. They name the vehicle and the item, which can show on a locked screen. The push service sees that your server sent something, and when.
- **What the server connects to**, on TCP 443 only, and only for browsers your users turn on:

  | Browser | Host |
  |---|---|
  | Chrome, Android, most Chromium browsers | `fcm.googleapis.com` (beta and dev builds: `jmtNN.google.com`) |
  | Safari on iPhone, iPad and Mac | `*.push.apple.com` (usually `web.push.apple.com`) |
  | Firefox | `*.push.services.mozilla.com` (usually `updates.push.services.mozilla.com`) |
  | Edge on Windows | `*.notify.windows.com` |

  Addresses on any other host are refused, so a user can't point the server at something else.
- **Signing out** turns off that browser. Changing your password or two-factor settings, or **Sign out other devices**, turns off all the others. Admin disable and password or two-factor resets turn off all of them.
- The server's push key is created on first use and stored sealed in the database, so backups include it.

**If the server has restricted egress**

Run a relay that only forwards to the push services, and point Drivestead at it with `DRIVESTEAD_PUSH_RELAY`. TLS still runs end to end between the app and the push service; the relay reads only the server name to pick the destination. One relay covers every browser, and no network aliases are needed.

```yaml
  push-relay:
    image: nginx:stable-alpine   # pin by digest
    entrypoint: ["nginx", "-g", "daemon off;"]
    user: "101"
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    tmpfs: ["/tmp", "/var/cache/nginx"]
    volumes: ["./push-relay.conf:/etc/nginx/nginx.conf:ro"]
    restart: unless-stopped
    networks: [backend, edge]
```

```nginx
# push-relay.conf
worker_processes 1;
error_log /dev/stderr warn;
pid /tmp/nginx.pid;
events { worker_connections 64; }
stream {
    resolver 1.1.1.1 9.9.9.9 valid=300s ipv6=off;
    map $ssl_preread_server_name $push_upstream {
        hostnames;
        fcm.googleapis.com             $ssl_preread_server_name:443;
        "~^jmt[0-9]{1,3}\.google\.com$"  $ssl_preread_server_name:443;
        .push.apple.com                $ssl_preread_server_name:443;
        .push.services.mozilla.com     $ssl_preread_server_name:443;
        .notify.windows.com            $ssl_preread_server_name:443;
        default                        127.0.0.1:9;   # anything else is refused
    }
    server {
        listen 443;
        ssl_preread on;
        proxy_pass $push_upstream;
        proxy_connect_timeout 15s;
        proxy_timeout 1m;
    }
}
```

Then set `DRIVESTEAD_PUSH_RELAY=push-relay:443` on the `drivestead` service and recreate both. Check it with **Send test** next to a device.

## Passkeys

Each user can add passkeys under **Settings → Security** and then sign in, or confirm admin actions, with Face ID, a fingerprint or a device PIN. They're optional: the password and two-factor keep working.

Passkeys are tied to the host name in `DRIVESTEAD_BASE_URL`, so:

- The address must be a host name over HTTPS (or `http://localhost` for testing). An IP address can't use passkeys.
- **Changing the host name breaks every passkey.** Users sign in with their password and add new ones.
- They're only offered to accounts with a password, and not at all when `DRIVESTEAD_DISABLE_PASSWORD_LOGIN` is set.
- An admin password reset or two-factor reset (in the app or with `drivestead reset-password` / `drivestead reset-mfa`) removes that user's passkeys.
- Changing your own password, or using **Sign out other devices**, also removes your passkeys unless you untick **Also remove my passkeys**. Add them again afterwards.

No outbound access is needed.

## Single sign-on

SSO is optional, and both protocols can be enabled together. Users sign in with SSO, and then complete their local two-factor check if they set one up.

**How SSO identities map to accounts**
1. An identity already linked to an account signs in as that account.
2. A signed-in user can link an identity in **Settings → Security**.
3. With `*_LINK_BY_USERNAME=true`, the username from the identity provider is matched to an existing account. Only enable this if the identity provider controls usernames.
4. With `*_AUTO_PROVISION=true`, unknown users get a new account with the user role.

### OpenID Connect (Authentik, Keycloak, Authelia, Entra ID…)

| Variable | Example |
|---|---|
| `DRIVESTEAD_OIDC_ISSUER` | `https://auth.example.com/application/o/drivestead/` |
| `DRIVESTEAD_OIDC_CLIENT_ID` | `drivestead` |
| `DRIVESTEAD_OIDC_CLIENT_SECRET_FILE` | `/run/secrets/drivestead_oidc_secret` |
| `DRIVESTEAD_OIDC_DISPLAY_NAME` | `Authentik` (the button label) |
| `DRIVESTEAD_OIDC_USERNAME_CLAIM` | `preferred_username` (default) |
| `DRIVESTEAD_OIDC_SCOPES` | `openid,profile,email` (default; comma-separated) |

Register the redirect URI `<DRIVESTEAD_BASE_URL>/api/auth/oidc/callback` with the provider. The app uses the authorization code flow with PKCE, state and nonce.

### SAML 2.0

| Variable | Example |
|---|---|
| `DRIVESTEAD_SAML_IDP_METADATA_URL` (or `_PATH`) | `https://idp.example.com/metadata.xml` |
| `DRIVESTEAD_SAML_SP_CERT_PATH`, `DRIVESTEAD_SAML_SP_KEY_PATH` | The service provider's signing key pair, mounted as secrets |
| `DRIVESTEAD_SAML_ENTITY_ID` | Defaults to `<DRIVESTEAD_BASE_URL>/api/auth/saml/metadata` |
| `DRIVESTEAD_SAML_USERNAME_ATTRIBUTE`, `DRIVESTEAD_SAML_EMAIL_ATTRIBUTE` | For example `uid`, `mail`. If unset, the NameID is used as the username |

Generate the key pair with this command:

```sh
openssl req -x509 -newkey rsa:3072 -nodes -days 1095 -subj "/CN=drivestead" -keyout saml.key -out saml.crt
```

Give the identity provider the metadata at `<DRIVESTEAD_BASE_URL>/api/auth/saml/metadata`. The ACS URL is `<DRIVESTEAD_BASE_URL>/api/auth/saml/acs`.

Only service-provider-initiated sign-in is supported, and assertions must be signed. SAML needs `DRIVESTEAD_COOKIE_SECURE=true`, because the cross-site POST from the identity provider requires a `SameSite=None; Secure` cookie.

## Backups and restore

### What a backup contains

A backup is one `.tar.gz` file with these items:
- `vet.db`: a consistent snapshot made with `VACUUM INTO`, while the app keeps running.
- `uploads/`: photos and receipts.
- `secret.key`: needed to decrypt the stored SMTP password and TOTP secrets.
- `manifest.json`: a description of the backup.

All users, vehicles, records, remembered stations and grades, settings and API keys live in the database.

> **Treat backups as sensitive.** They hold every user's data and the key to the stored secrets. Store them encrypted, for example in a `restic` or `borg` repository.

### Scheduled backups and retention

**Admin → Backup** can back up automatically and keep a rotating set of backups in the backup folder (`DRIVESTEAD_BACKUP_DIR`, default `/backups`).

- **Where they go.** Give `/backups` its own volume, so a lost or corrupted data volume doesn't take the backups with it. For a copy off the machine, see **Cloud copies** below. `compose.yaml` mounts the named volume `drivestead-backups`. To use a host folder instead, which is easy to sync offsite with `restic` or `rclone`:

  ```sh
  sudo install -d -o 65532 -g 65532 -m 0700 /srv/drivestead-backups
  ```

  ```yaml
      volumes:
        - drivestead-data:/data
        - /srv/drivestead-backups:/backups
  ```

  If nothing is mounted at `/backups`, backups go to `/data/backups` and Admin → Backup shows a warning.
- **Schedule.** Daily or weekly, at a time and in a time zone you choose. If the container is down at that time, the backup runs once when it's back up. A failed run is retried every hour until the next scheduled time.
- **How each backup is made.** A `VACUUM INTO` snapshot is taken while the app keeps running. The archive is written to a hidden temp file (mode 0600) and fsynced. It is then read back and fully checked: its SHA-256, the file list, the manifest, and `PRAGMA integrity_check` on the database inside. Only then is it renamed into place, next to a small `.json` file that records its checksum. Before starting, the app checks there is room for about 1.5× the last backup plus 500 MB.
- **Retention.** Keep the last *N* scheduled backups (default 7), plus the newest backup of each of the last *N* weeks (default 4) and the last *N* months (default 6). Pre-upgrade backups keep the last *N* (default 10, 0 = all). Rotation runs only after a backup passes verification. It never deletes manual backups, unverified files, or the newest good backup. Deleting by hand also refuses to remove the only verified backup.
- **The list.** Admin → Backup lists the folder's backups with Download, Verify again, Restore and Delete. Download, Restore and Delete ask for your password, just like the other high-impact admin actions.
- **Alerts.** Every backup, rotation, download, restore and delete goes to the audit log. If a scheduled backup fails, or none has succeeded for two periods, admins with a verified email address get an email through your SMTP settings, at most once a day.
- **Encryption (optional, off by default).** Turn it on to encrypt backups with a passphrase using [age](https://age-encryption.org), giving `.tar.gz.age` files. Decrypt one anywhere with `age -d -o backup.tar.gz backup.tar.gz.age`. The app stores the passphrase, encrypted with its secrets key, so scheduled runs can use it. That means encryption protects copies that leave the server, not someone who already has the data volume. **Keep the passphrase in a password manager.** Without it, encrypted backups can't be restored. Changing the passphrase doesn't re-encrypt older backups. To restore a saved one, enter its old passphrase when asked.

### Cloud copies (S3-compatible storage)

**Admin → Backup → Cloud copies** uploads every scheduled and **Back up now** backup to a bucket on Backblaze B2, Wasabi, AWS S3 or another S3-compatible service, once it has passed its local check. It is off by default. Backups made with `drivestead backup` aren't uploaded on their own, so an upgrade script never depends on the network; copy one with the cloud button on its row.

**Set it up**

1. Create a private bucket, and an access key **limited to that bucket** (list, read, write and delete).
2. Enter the endpoint, region, bucket and key. Endpoints look like `s3.<region>.backblazeb2.com`, `s3.<region>.wasabisys.com` or `s3.<region>.amazonaws.com`. Only TLS endpoints are accepted.
3. Set the passphrase, **save it outside this server**, and tick the box that says you did.
4. **Test connection** writes, reads, lists and deletes a small file. Then save.

**What to know**

- **Copies are always encrypted** with age, even if local backups aren't. They hold `secret.key`, so without encryption the storage provider could read every stored secret. The passphrase is the same one local encrypted backups use. **If the server is lost and you don't have the passphrase, the copies can't be opened.** After a passphrase change, uploads stop until you confirm you saved the new one. Older copies keep the old passphrase.
- **Give each server its own folder** (or bucket). Retention acts on every backup in the folder.
- **Retention** is separate from local retention (default: last 14, plus 8 weekly and 12 monthly). It removes only scheduled copies. Files that aren't Drivestead backups are never touched.
- **Failures** show on the page, are retried every hour, and are emailed to admins at most once a day (if failure alerts are on).
- **Protecting against a compromised server.** The server holds a key that can delete copies. To stop that, turn on **versioning and Object Lock** (compliance mode) on the bucket, with a default retention such as 30 days. A delete then only hides a copy; you can bring it back from the provider's console. Because hidden and old versions still take space, add a **lifecycle rule** that removes non-current versions after the lock ends, and one that aborts incomplete multipart uploads after a few days. A connection test leaves its small test file locked too.
- **Cost.** Providers may bill a minimum storage duration for deleted files (Wasabi does), so check before choosing a short retention.

**Backblaze B2 specifics**

- Create an **application key** for the one bucket. The master key doesn't work with B2's S3 API. Tick **Allow List All Bucket Names** when creating it, which Backblaze says S3 clients need.
- B2 buckets keep every version by default, so copies the app removes are only hidden and **still take space**. In the B2 web console, set the bucket's lifecycle to keep prior versions for a number of days (such as 30). A custom rule can also cancel unfinished large uploads. Versions under Object Lock aren't removed until the lock ends.

**Restore onto a new server**

1. Install Drivestead and create an admin.
2. In **Cloud copies** (click **Show settings** if they are hidden), enter the endpoint, region, bucket, folder and keys, leave **Copy backups to cloud storage** off, and save.
3. **Show copies** → restore, and enter the old passphrase when asked.

The restored data includes the old cloud settings and schedule. If you restore onto a test machine, turn cloud copies off there, or it will upload to, and prune, the same folder.

To open a copy without Drivestead, download it from the bucket and run `age -d -o backup.tar.gz <file>.tar.gz.age`.

**If the server has restricted egress**

Run a TCP relay that only forwards to your storage host, give it that host name as an alias on the app's network, and list the name in `DRIVESTEAD_BACKUP_S3_PRIVATE_HOSTS`. TLS still runs end to end between the app and the provider. For example, on a Compose stack where `backend` is internal and `edge` has internet access:

```yaml
  s3-relay:
    image: nginx:stable-alpine   # pin by digest
    entrypoint: ["nginx", "-g", "daemon off;"]
    user: "101"
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    tmpfs: ["/tmp", "/var/cache/nginx"]
    volumes: ["./s3-relay.conf:/etc/nginx/nginx.conf:ro"]
    restart: unless-stopped
    networks:
      backend:
        aliases: [s3.us-west-004.backblazeb2.com]   # your endpoint
      edge: {}
```

```nginx
# s3-relay.conf
worker_processes 1;
error_log /dev/stderr warn;
pid /tmp/nginx.pid;
events { worker_connections 64; }
stream {
    resolver 1.1.1.1 9.9.9.9 valid=300s ipv6=off;   # not Docker DNS: it would return the alias
    server {
        listen 443;
        set $storage s3.us-west-004.backblazeb2.com;   # your endpoint
        proxy_pass $storage:443;
        proxy_connect_timeout 15s;
        proxy_timeout 10m;
    }
}
```

### Make a backup

- **In the app:** **Admin → Backup → Back up now** saves a verified backup to the backup folder. **Download backup** makes one on the fly and downloads it without keeping a copy on the server. Downloading asks for your password first unless you signed in or confirmed it in the last 5 minutes. The same applies to restoring, deleting backups, changing backup settings, changing users, issuing API keys, and changing SMTP or API settings.
- **From the host:**

  ```sh
  docker exec drivestead /drivestead backup                     # verified backup in the backup folder
  docker exec drivestead /drivestead backup -kind pre-upgrade   # same, labeled pre-upgrade (own retention)
  docker exec drivestead /drivestead backup -out - > drivestead-backup-$(date +%F).tar.gz   # raw archive to stdout
  ```

  `drivestead backup` prints the path of the new file and exits non-zero if the backup or its verification fails, so scripts can stop an upgrade on failure. It never runs migrations, so a pre-upgrade backup captures the database exactly as the running version left it.

- **Volume-level:** a snapshot of the `drivestead-data` volume taken while the container is stopped is also a complete backup.

### Restore

- **In the app:** use **Restore** on a saved backup, or **Admin → Backup → Restore from file…** to upload one (`.tar.gz`, or `.tar.gz.age` if encrypted).
  1. The app checks the archive: for a saved backup, its recorded checksum first, then: the allowed file names, the database integrity check, and that it is a Drivestead database.
  2. It stages the archive and exits.
  3. Docker restarts the container (`restart: unless-stopped`), and the backup is applied before the database opens.
  4. Sign in again.
- **From the host:**

  ```sh
  docker cp backup.tar.gz drivestead:/data/tmp/restore.tar.gz
  docker exec drivestead /drivestead restore /data/tmp/restore.tar.gz
  docker restart drivestead   # applies the staged restore; /data/tmp is emptied at start
  ```

**A restore doesn't hand access back.** Everything goes back to how it was in the backup, including accounts, passwords, two-factor settings and vehicle sharing, with these exceptions:
- Passkeys removed since the backup stay removed: only those also in the database being replaced are kept. Restoring onto a new server keeps none, so sign in with your password and add them again.
- Push notifications stay on only for devices that are subscribed both in the backup and now. Restoring onto a new server turns them all off.
- Every sign-in session and remembered device is removed, so a phone you forgot after the backup was taken stays forgotten. Everyone signs in again, and phones need to choose **Save on this device** again for offline documents.
- API keys that were revoked since the backup stay revoked.
- The backup schedule counts as just saved, so it waits for its next time instead of running and rotating straight away.

After restoring an old backup, check **Admin → Users** for accounts you had disabled or whose password you had reset since then. Scheduled reports and reminder emails that the backup hadn't yet sent may be sent again.

The data it replaces is kept in `/data/pre-restore-<timestamp>/`. Delete those folders once you're happy with the restore.

## Upgrading

1. Pull or build the new image, then redeploy the stack.
2. When the new version changes the database, it first saves a verified **pre-upgrade** backup in the backup folder, as the earlier version left it, and then applies its migrations. The log names the file, and **Admin → Backup** lists it. It has your usual settings: encrypted if you turned that on, and kept by the pre-upgrade limit.
3. To go back, start the earlier image again. If it can't work with the upgraded database, restore the pre-upgrade backup there. A backup made by a newer version can't be restored into an older one.

While this runs, the app answers "backing up and upgrading its database". `/healthz` stays healthy and `/readyz` is ready when it's done. It takes seconds, or minutes with many gigabytes of photos and documents.

**If the backup fails, the upgrade doesn't happen.** The app stops and the log says why, for example too little disk space or a folder it can't write to. Your data is unchanged, so the earlier image still starts. Fix the cause and start again. As a last resort, copy the data volume yourself and set `DRIVESTEAD_UPGRADE_BACKUP=false` for one start.

A backup made by your own script just before counts too (`docker exec drivestead /drivestead backup -kind pre-upgrade`): when nothing was logged in the app after it, no second one is made. A new installation, and a start that applies a restore, don't make one either.

### Upgrading from the old names

Early builds used "vet" internally: `VET_` settings, a `vet` container and service, and `vet` volumes. Your data carries over, but check these before switching:

- **Settings.** `VET_` names still work, with a warning at startup. Rename them to `DRIVESTEAD_` when convenient. If both are set, the `DRIVESTEAD_` one wins.
- **Volumes.** The current `compose.yaml` uses new project and volume names, so on its own it would start with an empty database. Point it at your old volumes first (check their names with `docker volume ls`):

  ```yaml
  volumes:
    drivestead-data:
      name: vet_vet-data
      external: true
    drivestead-backups:
      name: vet_vet-backups
      external: true
  ```

  Keeping your existing compose file also works.
- **Old container.** Stop and remove it first (`docker compose -p vet down`, without `-v`), so the two don't share a port or a database.
- **Proxy.** If your reverse proxy reaches the app by container name, change `vet` to `drivestead`.
- **Unchanged.** The database file (`vet.db`), the encryption key, sign-ins, API keys and existing backups stay as they are. `/vet` still works as a command inside the image.

## Admin command line

Run these with `docker exec -it drivestead /drivestead <command>`:

| Command | Use |
|---|---|
| `create-admin -username NAME` | Create an admin, for example if you lost the only one. Prompts for the password. |
| `reset-password -username NAME` | Set a new password and sign the user out everywhere. |
| `reset-mfa -username NAME` | Remove a lost second factor. |
| `backup [-kind manual\|pre-upgrade]` | Make a verified backup in the backup folder. |
| `backup -out FILE\|-` | Write a raw full backup to a file (`-` streams to stdout). |
| `restore FILE` | Stage a backup to apply at the next start. |
| `migrate` | Make a pre-upgrade backup if migrations are pending, apply them and exit. |
| `version` | Print the version. |

Passwords are read from the terminal, or from `-password-file`. They are never taken from command-line arguments, which show up in process lists.

## Testing checklist

A walk-through to confirm a deployment works. For an automated browser run through the main screens, against a throwaway copy on the same host, see [e2e/README.md](../e2e/README.md) (`./e2e/run.sh`).

1. **Health.** `docker ps` shows the container as `healthy`. `curl -s http://127.0.0.1:8080/readyz` returns `{"status":"ready"}`.
2. **Hardening.** Check the container's runtime settings:

   ```sh
   docker inspect drivestead --format 'user={{.Config.User}} ro={{.HostConfig.ReadonlyRootfs}} caps={{.HostConfig.CapDrop}} sec={{.HostConfig.SecurityOpt}}'
   ```

   Expected output: `user=65532:65532 ro=true caps=[ALL] sec=[no-new-privileges:true]`.
3. **Headers.** `curl -sI https://drivestead.yourdomain/` shows `Content-Security-Policy`, `Strict-Transport-Security`, `X-Frame-Options: DENY` and `X-Content-Type-Options: nosniff`.
4. **Setup.** Complete setup with the token. Reload the page: the setup page is gone and the token no longer works.
5. **Two-factor.**
   - Enable TOTP and save the recovery codes.
   - Sign out and back in: a code is required.
   - Try a recovery code once, then try the same code again. The second attempt is refused.
6. **Data.**
   - Add a vehicle and a few fill-ups, including one partial fill. MPG appears only on full fills.
   - Log a service with parts, add an upgrade, and schedule a service by "whichever comes first".
7. **Photos.** Upload a phone photo. It appears upright, and its location data is stripped. The first photo of a vehicle becomes its cover.
8. **Isolation.** Create a second user (**Admin → Users**) and sign in as them in a private window. They see none of the first user's data. Opening `/vehicles/1` shows nothing.
9. **Email.** Configure SMTP and send a test. Verify an address under **Settings → Profile**.
10. **API.**
    1. In **Admin → API & AI**, enable the API and create a read-only key. Then call:

       ```sh
       curl -s -H "Authorization: Bearer <key>" https://drivestead.yourdomain/api/vehicles
       ```

    2. The same call with `-X POST` is refused with 403.
    3. Revoke the key: the call returns 401.
11. **Backup and restore.**
    1. Download a backup.
    2. Change something.
    3. Restore the backup. The container restarts by itself and the change is gone.
12. **Passkeys.** Under **Settings → Security**, add one. Sign out and use **Sign in with a passkey**.
13. **Push.** Under **Settings → Preferences**, turn notifications on and send a test.
14. **Proxy IPs.** **Admin → Audit Log** shows your real client IP, not the proxy's. If it shows the proxy's, check `DRIVESTEAD_TRUSTED_PROXIES`.

## Troubleshooting

| Symptom | Fix |
|---|---|
| Container exits right away | `docker logs drivestead`. A configuration error names the variable. |
| Login works but you're immediately signed out | You're on plain HTTP with secure cookies. Use HTTPS, or `DRIVESTEAD_COOKIE_SECURE=false` for testing. |
| "CSRF check failed" | `DRIVESTEAD_BASE_URL` doesn't match the URL in the browser (scheme, host or port). |
| All users share the proxy's IP in the audit log | Set `DRIVESTEAD_TRUSTED_PROXIES` to the proxy's network. |
| Restore didn't apply | The container needs a restart policy (`unless-stopped`). Check the logs for `restore`. |
| Permission denied on `/data` | The volume must be writable by UID 65532. A new named volume is set up automatically. For a bind mount, run `chown -R 65532:65532 <dir>`. |
| Lost the only admin password | `docker exec -it drivestead /drivestead reset-password -username <admin>` |
