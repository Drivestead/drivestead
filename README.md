<h1 align="center">
  <picture>
    <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="docs/images/banner-narrow-dark.webp">
    <source media="(max-width: 600px)" srcset="docs/images/banner-narrow-light.webp">
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/banner-dark.webp">
    <img src="docs/images/banner-light.webp" alt="Drivestead: know what your vehicles cost to run" width="100%">
  </picture>
</h1>

<p align="center"><em>Home is where the car is.</em></p>

<p align="center">
  Drivestead is a self-hosted web app for tracking what your vehicles cost to run: fuel, service, upgrades and upcoming maintenance.
  It ships as one small Docker container with an embedded database, is built for phones first, and puts security first.
</p>

<p align="center">
  <a href="https://github.com/Drivestead/drivestead/releases/latest"><img src="https://img.shields.io/github/v/release/Drivestead/drivestead?label=release&amp;labelColor=2a303b&amp;color=2f6690" alt="Latest release"></a>
  <a href="https://github.com/Drivestead/drivestead/actions/workflows/ci.yml?query=branch%3Amain"><img src="https://img.shields.io/github/actions/workflow/status/Drivestead/drivestead/ci.yml?branch=main&amp;label=checks&amp;labelColor=2a303b" alt="Status of the automated checks"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-2f6690?labelColor=2a303b" alt="License: AGPL-3.0"></a>
</p>

<p align="center">
  <b><a href="#quick-start">Quick start</a></b> &nbsp;&nbsp;
  <b><a href="docs/SETUP.md">Setup guide</a></b> &nbsp;&nbsp;
  <b><a href="https://drivestead.app">Website</a></b> &nbsp;&nbsp;
  <b><a href="CHANGELOG.md">Changelog</a></b>
</p>

> [!NOTE]
> **AI assistance disclosure:** Most of Drivestead's code and documentation is written with AI tools. A human maintainer directs the work, decides what ships and uses the app every day. Changes go through automated tests and security scans, but the code hasn't had an independent professional audit. Found a problem? See [SECURITY.md](SECURITY.md).

## Highlights

- **Fill-ups in seconds.** Enter any two of volume, price and total, and the third is worked out. Economy is measured between full tanks, so partial fills don't skew it.
- **Maintenance that comes to you.** Schedule by mileage, date or whichever comes first. Due dates are estimated from your recent driving, with email and push alerts.
- **The whole cost.** Fuel, service, upgrades and other expenses, per vehicle and per mile, with reports you design yourself.
- **Tires and issues too.** Tread, age and miles for every tire, problems with photos until they are fixed, and one timeline with everything.
- **Papers in your pocket.** Registration, insurance and warranties, with expiry reminders and optional offline copies on your phone.
- **Yours to keep.** One container, one data folder, optional encrypted backups, CSV export, and imports from Fuelly, LubeLogger or any CSV.
- **Locked down by default.** No open sign-up, two-factor and passkeys, optional single sign-on, and a non-root, read-only container.

<picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/home-dark.webp"><img src="docs/images/home-light.webp" alt="Home page with the odometer and economy of two sample vehicles, the next service due, an expiring document and the last 12 months of spending" width="100%"></picture>

<table>
  <tr>
    <th width="33%">Log a fill-up</th>
    <th width="33%">Follow your economy</th>
    <th width="33%">See what's due</th>
  </tr>
  <tr>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/fillup-phone-dark.webp"><img src="docs/images/fillup-phone-light.webp" alt="Fill-up form on a phone with the odometer, gallons and price filled in and the total worked out" width="100%"></picture></td>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/fuel-phone-dark.webp"><img src="docs/images/fuel-phone-light.webp" alt="Fuel page of a sample vehicle on a phone, with a chart of the MPG of each tank" width="100%"></picture></td>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/service-phone-dark.webp"><img src="docs/images/service-phone-light.webp" alt="Service page on a phone, with an oil change that is approaching" width="100%"></picture></td>
  </tr>
</table>

<p align="center"><sub>Screenshots show sample vehicles.</sub></p>

## Quick start

```sh
mkdir drivestead && cd drivestead
R=https://raw.githubusercontent.com/Drivestead/drivestead/v0.4.0
curl -fsSLO --retry 3 $R/compose.yaml
curl -fsSL --retry 3 -o .env $R/.env.example
# edit .env: set DRIVESTEAD_BASE_URL and DRIVESTEAD_TRUSTED_PROXIES
docker compose pull
docker compose up -d
docker compose logs drivestead | grep -i "setup"   # one-time setup token
```

These download the published image from [Docker Hub](https://hub.docker.com/r/drivestead/drivestead) (amd64 and arm64). The same image is on GitHub as `ghcr.io/drivestead/drivestead`. [Verify its signature](docs/SETUP.md#verify-an-image) if you like.

Open the URL you set as `DRIVESTEAD_BASE_URL`, paste the setup token and create the administrator account.

Set `DRIVESTEAD_TRUSTED_PROXIES` to your reverse proxy's [address or Docker network](docs/REVERSE-PROXY.md#the-three-settings-that-matter), or leave it empty if there is no proxy.

To try it on your own machine without HTTPS, set `DRIVESTEAD_BASE_URL=http://localhost:8080` and `DRIVESTEAD_PUBLISH=127.0.0.1:8080`.

To build from source instead, clone the repository, copy `.env.example` to `.env` and run `docker compose up -d --build`.

See [docs/SETUP.md](docs/SETUP.md) for the full guide. It covers every setting, reverse proxy examples, SSO, email, backups, upgrades and the admin command line. [Network requirements](docs/SETUP.md#network-requirements) lists the ports to open and the feature each one is for.

## Features

Open a section for the details.

<details>
<summary><b>Vehicles</b></summary>

- Track any number of vehicles. Each has photos, a cover image, VIN, plate, purchase details and notes.
- Archive vehicles you've sold and keep their history.

</details>

<details>
<summary><b>Fuel</b></summary>

- A one-tap fill-up screen with numeric keypads. It defaults to the current time and your last-used vehicle, and shows the previous odometer reading.
- Enter any two of volume, price per unit and total, and the third is calculated.
- An alert when a vehicle's economy drops noticeably below its usual, by email, push or both.
- Accurate economy: MPG (or L/100 km, km/L) is measured only between full fill-ups. Partial fills roll into the next full one, and a missed fill-up breaks the chain instead of skewing the numbers.
- Track by odometer reading (the default) or by trip distance per fill-up. This is a per-user setting.
- Optional station and fuel grade fields. Past entries are remembered for quick selection.

</details>

<details>
<summary><b>Service, upgrades and other expenses</b></summary>

- Service records, each maintenance or a repair, with the type, date, odometer, shop or DIY, cost, notes and a parts list. Attach receipts as photos or PDFs.
- Service types you can extend, rename or hide.
- A separate upgrades section for planned, installed and removed modifications, with cost, part numbers and photos.
- Other expenses such as insurance, registration, parking and washes, in categories, counted in the totals.

</details>

<details>
<summary><b>Warranties and search</b></summary>

- Note the warranty on a part, repair, upgrade or the whole vehicle: an end date, an end mileage, or whichever comes first. See what's still covered and get told once when the end is near and once when it ends.
- Search every vehicle you can see for a service, part, shop, upgrade, expense, station, document or note.
- Choose email, push, both or neither for each kind of alert.

</details>

<details>
<summary><b>Tires, issues and timeline</b></summary>

- Tires by set or one by one, staggered sizes included: where each one sits, its miles, tread, age and cost, with the wheels they are on. Rotations and seasonal swaps are kept as a history.
- A replacement date worked out from your own tread readings, or from the age of the tire, in the schedule with an alert.
- Note a problem when you notice it, with a photo, and close it with the service that fixed it.
- One timeline per vehicle with everything logged on it, in date order, and a mileage chart with markers that lead to each entry.

</details>

<details>
<summary><b>Scheduled maintenance</b></summary>

- Schedule services by mileage, by date, or by whichever comes first. Recurring schedules roll forward automatically.
- Logging a service of the linked type completes the reminder.
- Each service shows as approaching, due or past due. You set the thresholds.
- Mileage-based services get a predicted "due around" date, estimated from your recent driving, with a confidence level. Confident estimates can warn you before your next fill-up, and are always labelled as estimates.
- Optional email reminders and phone or desktop push notifications when a service changes state, plus a weekly nudge while it's overdue.
- A maintenance history PDF for a vehicle, with or without costs, to hand to a buyer.

</details>

<details>
<summary><b>Vehicle documents</b></summary>

- Keep the registration, insurance card, inspection, emissions test, title and other papers with each vehicle: number, issuer, issue and expiry dates, notes, and up to four photos or PDFs (front and back of a card, or pages).
- Expiry reminders by email, in the same digest as scheduled services, using your lead time or a per-document "remind me N days before". Expiring documents also show on the dashboard.
- People you share a vehicle with can view and save its documents. Only the owner adds, changes or deletes them, and only the owner gets the expiry emails.
- Optionally save a document on your phone for offline use, so you can show your insurance card with no signal. It's off by default for each document and removed when you sign out.

</details>

<details>
<summary><b>Dashboard and reports</b></summary>

- Spending over the last 12 months, fuel spend, total cost per mile, fuel cost per mile, average economy and distance driven.
- A monthly cost chart split into fuel, service, upgrades and other expenses, with a table view, and a monthly economy trend.
- Per-vehicle economy and cost per mile.
- A year in review, and fuel prices compared by station.
- CSV export for every record type.
- Scheduled reports you design yourself: pick the metrics, vehicles (including ones shared with you) and period (last week, month, quarter or year, month or year to date, or the last N days), compare with the period before, and break it down per vehicle. They're emailed weekly, monthly, quarterly or yearly, or on demand, with an optional CSV, and every report sent is kept in its history.

</details>

<details>
<summary><b>Bring your history</b></summary>

- Import from Fuelly (fuel-up and service CSVs) and LubeLogger (Fuel, Service, Repairs and Upgrades CSV exports, or a zip of them), with a preview, unit and locale detection, duplicate skipping and one-click undo.
- Import your own spreadsheet: a downloadable CSV template, or any CSV with its columns matched by hand. See [docs/IMPORT.md](docs/IMPORT.md).

</details>

<details>
<summary><b>Accounts and security</b></summary>

- Optional passkeys: sign in and confirm admin actions with Face ID, a fingerprint or a device PIN. Password and two-factor stay as the fallback.
- Role-based access. The first account is the administrator, and only administrators create accounts. There is no open sign-up.
- Two-factor sign-in with an authenticator app (TOTP) or emailed codes, plus one-time recovery codes.
- Optional single sign-on with OpenID Connect or SAML 2.0. Local two-factor still applies after SSO.
- Per-user settings: username, email, password, two-factor, units (US or metric), currency, time zone, fuel tracking mode, reminder thresholds, highlight color and how vehicles look on Home.
- A full audit log of security events.

</details>

<details>
<summary><b>API for other apps</b></summary>

- A documented REST API (OpenAPI 3.1) for scripts, home automation and AI assistants.
- Administrators enable the API and issue keys. Each key is read-only or read-write, is tied to one user and must expire.
- [AI assistants](docs/AI-ASSISTANTS.md) can read your records over MCP: off by default and read-only, with their own kind of key or a sign-in you approve.

</details>

<details>
<summary><b>Operations</b></summary>

- One container with SQLite (WAL mode) and data in a single `/data` volume.
- One-click full backup and restore from the admin page. A restore is verified first and then applied on an automatic restart.
- Scheduled local backups (daily or weekly) to their own volume, each one read back and verified, with configurable retention (last N, weekly, monthly), optional passphrase encryption (age), and email alerts on failure.
- Optional encrypted cloud copies to S3-compatible storage (Backblaze B2, Wasabi, AWS S3), with their own retention and restore from the bucket.
- Works behind a reverse proxy, including on a sub-path such as `https://example.com/drivestead/`, with [tested examples](docs/REVERSE-PROXY.md) for Caddy, nginx, Nginx Proxy Manager, SWAG, Traefik and Cloudflare.
- Installable as a PWA, with light and dark modes and a highlight color for each user.
- An automatic, checked backup before a new version changes the database.
- An optional daily check for new releases, off by default.
- Images for amd64 and arm64.
- Hide features nobody uses, for everyone, from the admin page. Nothing is deleted.

</details>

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

<details>
<summary><b>Built with</b></summary>

| Layer | Technology |
|---|---|
| Backend | Go, standard-library `net/http` routing, `log/slog` |
| Database | SQLite in WAL mode via [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) (pure Go, no CGO). Type-safe queries generated by [sqlc](https://sqlc.dev); migrations by [goose](https://github.com/pressly/goose), embedded and run on start |
| Auth | Argon2id passwords, server-side sessions, RFC 6238 TOTP, [go-oidc](https://github.com/coreos/go-oidc), [crewjam/saml](https://github.com/crewjam/saml) |
| Images | Magic-byte type checks, EXIF stripping and auto-rotation, thumbnails ([x/image](https://pkg.go.dev/golang.org/x/image), [gen2brain/heic](https://github.com/gen2brain/heic)) |
| Frontend | TypeScript, React, Vite, Tailwind CSS, TanStack Query, React Hook Form + Zod, Recharts, lucide icons. Compiled and embedded in the Go binary |
| Container | Multi-stage build on a distroless, non-root base image (about 35 MB) |
| CI | Race-enabled tests, staticcheck, gosec, govulncheck, npm audit, Semgrep, Gitleaks and Trivy image and filesystem scans |

</details>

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
