<p align="center"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-dark.svg"><img src="docs/images/logo.svg" alt="Drivestead" width="360"></picture></p>

# Drivestead

*Home is where the car is.*

Self-hosted vehicle expense tracker: fuel, service, upgrades and documents.

A self-hosted web app for tracking what your vehicles cost to run: fuel, service, upgrades and upcoming maintenance. It ships as one small Docker container with an embedded database, is built for phones first, and puts security first.

<p align="center">
  <img src="docs/images/dashboard-dark.png" alt="Dashboard with yearly cost, cost per mile, average MPG and a monthly cost chart" width="720"><br>
  <img src="docs/images/fillup-mobile.png" alt="Mobile fill-up form" width="240">
  <img src="docs/images/fuel-log-mobile.png" alt="Fuel log with MPG per fill-up" width="240">
</p>

## Features

**Vehicles**
- Track any number of vehicles. Each has photos, a cover image, VIN, plate, purchase details and notes.
- Archive vehicles you've sold and keep their history.

**Fuel**
- A one-tap fill-up screen with numeric keypads. It defaults to the current time and your last-used vehicle, and shows the previous odometer reading.
- Enter any two of volume, price per unit and total, and the third is calculated.
- Accurate economy: MPG (or L/100 km, km/L) is measured only between full fill-ups. Partial fills roll into the next full one, and a missed fill-up breaks the chain instead of skewing the numbers.
- Track by odometer reading (the default) or by trip distance per fill-up. This is a per-user setting.
- Optional station and fuel grade fields. Past entries are remembered for quick selection.

**Service and upgrades**
- Service records with the type, date, odometer, shop or DIY, cost, notes and a parts list. Attach receipts as photos or PDFs.
- Service types you can extend, rename or hide.
- A separate upgrades section for planned, installed and removed modifications, with cost, part numbers and photos.

**Warranties and search**
- Note the warranty on a part, repair, upgrade or the whole vehicle: an end date, an end mileage, or whichever comes first. See what's still covered and get told once when the end is near and once when it ends.
- Search every vehicle you can see for a service, part, shop, upgrade, expense, station, document or note.
- Choose email, push, both or neither for each kind of alert.

**Scheduled maintenance**
- Schedule services by mileage, by date, or by whichever comes first. Recurring schedules roll forward automatically.
- Logging a service of the linked type completes the reminder.
- Each service shows as approaching, due or past due. You set the thresholds.
- Mileage-based services get a predicted "due around" date, estimated from your recent driving, with a confidence level. Confident estimates can warn you before your next fill-up, and are always labelled as estimates.
- Optional email reminders and phone or desktop push notifications when a service changes state, plus a weekly nudge while it's overdue.
- A maintenance history PDF for a vehicle, with or without costs, to hand to a buyer.

**Vehicle documents**
- Keep the registration, insurance card, inspection, emissions test, title and other papers with each vehicle: number, issuer, issue and expiry dates, notes, and up to four photos or PDFs (front and back of a card, or pages).
- Expiry reminders by email, in the same digest as scheduled services, using your lead time or a per-document "remind me N days before". Expiring documents also show on the dashboard.
- People you share a vehicle with can view and save its documents. Only the owner adds, changes or deletes them, and only the owner gets the expiry emails.
- Optionally save a document on your phone for offline use, so you can show your insurance card with no signal. It's off by default for each document and removed when you sign out.

**Dashboard and reports**
- Year-to-date spending, fuel spend, total cost per mile, fuel cost per mile, average economy and distance driven.
- A monthly cost chart split into fuel, service and upgrades, with a table view, and a monthly economy trend.
- Per-vehicle economy and cost per mile.
- A year in review, and fuel prices compared by station.
- CSV export for every record type.
- Scheduled reports you design yourself: pick the metrics, vehicles (including ones shared with you) and period (last week, month, quarter or year, month or year to date, or the last N days), compare with the period before, and break it down per vehicle. They're emailed weekly, monthly, quarterly or yearly, or on demand, with an optional CSV, and every report sent is kept in its history.

**Bring your history**
- Import from Fuelly (fuel-up and service CSVs) and LubeLogger (Fuel, Service, Repairs and Upgrades CSV exports, or a zip of them), with a preview, unit and locale detection, duplicate skipping and one-click undo.

**Accounts and security**
- Optional passkeys: sign in and confirm admin actions with Face ID, a fingerprint or a device PIN. Password and two-factor stay as the fallback.
- Role-based access. The first account is the administrator, and only administrators create accounts. There is no open sign-up.
- Two-factor sign-in with an authenticator app (TOTP) or emailed codes, plus one-time recovery codes.
- Optional single sign-on with OpenID Connect or SAML 2.0. Local two-factor still applies after SSO.
- Per-user settings: username, email, password, two-factor, units (US or metric), currency, time zone, fuel tracking mode and reminder thresholds.
- A full audit log of security events.

**API for other apps**
- A documented REST API (OpenAPI 3.1) for scripts, home automation and AI assistants.
- Administrators enable the API and issue keys. Each key is read-only or read-write, is tied to one user and must expire.
- [AI assistants](docs/AI-ASSISTANTS.md) can read your records over MCP: off by default and read-only, with their own kind of key or a sign-in you approve.

**Operations**
- One container with SQLite (WAL mode) and data in a single `/data` volume.
- One-click full backup and restore from the admin page. A restore is verified first and then applied on an automatic restart.
- Scheduled local backups (daily or weekly) to their own volume, each one read back and verified, with configurable retention (last N, weekly, monthly), optional passphrase encryption (age), and email alerts on failure.
- Optional encrypted cloud copies to S3-compatible storage (Backblaze B2, Wasabi, AWS S3), with their own retention and restore from the bucket.
- Works behind a reverse proxy, including on a sub-path such as `https://example.com/drivestead/`, with [tested examples](docs/REVERSE-PROXY.md) for Caddy, nginx, Nginx Proxy Manager, SWAG, Traefik and Cloudflare.
- Installable as a PWA, with light and dark modes.
- Images for amd64 and arm64.

## Built with

| Layer | Technology |
|---|---|
| Backend | Go, standard-library `net/http` routing, `log/slog` |
| Database | SQLite in WAL mode via [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) (pure Go, no CGO). Type-safe queries generated by [sqlc](https://sqlc.dev); migrations by [goose](https://github.com/pressly/goose), embedded and run on start |
| Auth | Argon2id passwords, server-side sessions, RFC 6238 TOTP, [go-oidc](https://github.com/coreos/go-oidc), [crewjam/saml](https://github.com/crewjam/saml) |
| Images | Magic-byte type checks, EXIF stripping and auto-rotation, thumbnails ([x/image](https://pkg.go.dev/golang.org/x/image), [gen2brain/heic](https://github.com/gen2brain/heic)) |
| Frontend | TypeScript, React, Vite, Tailwind CSS, TanStack Query, React Hook Form + Zod, Recharts, lucide icons. Compiled and embedded in the Go binary |
| Container | Multi-stage build on a distroless, non-root base image (about 35 MB) |
| CI | Race-enabled tests, staticcheck, gosec, govulncheck, npm audit, Semgrep, Gitleaks and Trivy image and filesystem scans |

## Quick start

```sh
mkdir drivestead && cd drivestead
R=https://raw.githubusercontent.com/Drivestead/drivestead/v0.2.0
curl -fsSLO $R/compose.yaml
curl -fsSL -o .env $R/.env.example
# edit .env: set DRIVESTEAD_BASE_URL and DRIVESTEAD_TRUSTED_PROXIES
docker compose pull
docker compose up -d
docker compose logs drivestead | grep -i "setup"   # one-time setup token
```

These download the published image, `ghcr.io/drivestead/drivestead` (amd64 and arm64). From 0.3.0 it is also on [Docker Hub](https://hub.docker.com/r/drivestead/drivestead). [Verify its signature](docs/SETUP.md#verify-an-image) if you like.

Open the URL you set as `DRIVESTEAD_BASE_URL`, paste the setup token and create the administrator account.

Set `DRIVESTEAD_TRUSTED_PROXIES` to your reverse proxy's [address or Docker network](docs/REVERSE-PROXY.md#the-three-settings-that-matter), or leave it empty if there is no proxy.

To try it on your own machine without HTTPS, set `DRIVESTEAD_BASE_URL=http://localhost:8080` and `DRIVESTEAD_PUBLISH=127.0.0.1:8080`.

To build from source instead, clone the repository, copy `.env.example` to `.env` and run `docker compose up -d --build`.

See [docs/SETUP.md](docs/SETUP.md) for the full guide. [Network requirements](docs/SETUP.md#network-requirements) lists the ports to open and the feature each one is for. It covers every setting, reverse proxy examples, SSO, email, backups, upgrades and the admin command line.

## Security

Security is a primary design goal.

**Container**
- Runs as a non-root user with a read-only root filesystem.
- Drops all Linux capabilities and sets `no-new-privileges`.

**Web security**
- A strict Content Security Policy with no inline scripts or styles.
- Secure, HttpOnly session cookies with the `__Host-` prefix.
- Optional "Keep me signed in on this device": a rotating, hashed device token in a path-scoped HttpOnly cookie, with a trusted-device list and one-tap revoke.
- CSRF tokens plus origin checks.
- Rate limiting and lockouts on sign-in.

**Data protection**
- Every query is scoped to the signed-in user.
- Uploads are re-encoded and served only to their owner.
- Stored secrets are encrypted with AES-256-GCM.

See [SECURITY.md](SECURITY.md) for how data is protected and how to report a vulnerability.

## Documentation

- [Setup and operations](docs/SETUP.md)
- [API](docs/API.md)
- [AI assistants](docs/AI-ASSISTANTS.md)
- [Contributing](CONTRIBUTING.md)
- [Architecture decisions](docs/DECISIONS.md)
- [Changelog](CHANGELOG.md)

## Development

You need Go (the version in `go.mod`) and Node 26.

```sh
make web        # build the frontend into web/dist
make run        # run on http://localhost:8080 with data in ./data
make test lint  # Go and frontend tests, vet, staticcheck, typecheck, eslint
make sec        # gosec, govulncheck, npm audit
```

For frontend work, run `npm run dev` in `web/`. It proxies `/api` to the Go server.

## License

Copyright (C) 2026 Drivestead (github.com/lv-michael). Licensed under the [GNU Affero General Public License v3.0 only](LICENSE), with no warranty. If you change Drivestead and let others use it over a network, set `DRIVESTEAD_SOURCE_URL` to where they can get your source. The Drivestead name and logo are not covered by the license. See [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).

Drivestead is free software, provided "as is" and without warranty. You use it at your own risk. To the extent the law allows, its creators aren't liable for any loss or damage, including lost data, missed maintenance or incorrect calculations. Keep your own backups, and follow your vehicle manufacturer's service schedule. See [sections 15 and 16 of the license](LICENSE).
