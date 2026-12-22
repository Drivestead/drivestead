# Drivestead

A self-hosted tracker for vehicle fuel mileage, service and upgrades.

> **Status: early development.** There is nothing to install yet. The features below are planned.

Drivestead keeps the full history of your vehicles on your own server. It runs as a single Docker container with a built-in database, and it's designed for logging a fill-up from your phone at the pump.

## Planned features

- **Vehicles:** details, notes and photos for each vehicle
- **Fuel logs:** accurate MPG that accounts for partial and missed fill-ups
- **Service records:** work done, parts, costs and receipts
- **Upgrades:** planned, installed and removed parts, with costs and photos
- **Reminders:** by mileage, by date, or whichever comes first
- **Dashboard:** MPG trends, cost per mile and spending by category
- **Your data:** CSV export and full backups, including photos
- **Mobile-first:** quick fill-up entry, light and dark mode, and add to home screen

## Security goals

- Login required, with no open registration
- Argon2id password hashing, server-side sessions, CSRF protection and login rate limiting
- Location data stripped from uploaded photos
- Non-root container with a read-only filesystem, except for the data folder
- Works behind a reverse proxy that handles HTTPS
- Two-factor authentication and single sign-on (OIDC) planned for later

## Planned tech stack

| Part | Technology |
|---|---|
| Backend | Go |
| Database | SQLite |
| Frontend | TypeScript, React, Vite, Tailwind CSS, shadcn/ui |
| Packaging | One Docker image for amd64 and arm64 |

## Roadmap

- [ ] Project scaffold, Docker setup and database
- [ ] Login and security
- [ ] Vehicles and photos
- [ ] Fuel logs and MPG
- [ ] Service records and upgrades
- [ ] Dashboard and reminders
- [ ] Export, backups, two-factor authentication and OIDC
- [ ] Security review

## License

No license has been chosen yet. All rights reserved.
