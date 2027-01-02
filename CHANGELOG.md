# Changelog

All notable changes to this project are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [0.4.1] - 2027-01-01

No database changes and no app changes. To get the fix, download `compose.yaml` again.

### Fixed

- The quick start failed on Docker Compose 2.40 and older with `required variable VET_BASE_URL is missing a value`, although `DRIVESTEAD_BASE_URL` was set. If the address is missing altogether, the app now says so in its log and does not start.

## [0.4.0] - 2027-01-01

**Upgrading from 0.3.0:** back up first. Seven database migrations (0026 to 0032) run on start; they only add columns, tables and triggers. From this version on, the app makes that backup itself (see below), so the first start takes a little longer. While it works, `/healthz` answers and `/readyz` does not: a script that waits for the app should ask `/readyz`.

### Added

- **Fuel economy drop alert.** When a vehicle's last three full tanks are noticeably worse than usual for it, you get an alert on its fuel log, by email, push or both. The switch, the threshold (15% to start) and the channels are under **Settings → Preferences → Notifications**. A tank can be marked unusual, for example after towing, to leave it out. On by default. Migration 0026 only adds columns and one table.
- The fuel CSV export has an `unusual_tank` column.
- Closing a form, or leaving the fill-up or report screen, asks first when you have typed something.
- **Import from any CSV.** A downloadable template covers vehicles, fill-ups, service records, upgrades, other expenses, scheduled services and warranties; Drivestead's CSV exports import the same way. For any other CSV you say what it holds and match its columns. The preview lists problems by row, and asks when a date or unit is unclear. Imports can be undone. See [docs/IMPORT.md](docs/IMPORT.md). Migration 0027 only adds columns and one table.
- **New version notice.** Admins can turn on a daily check for new releases under **Admin → System**, and choose whether it shows a banner. Off by default. The server asks `api.github.com` and sends nothing about your install. Drivestead never updates itself.
- **Choose how vehicles look on Home** under **Settings → Preferences → Vehicles on Home**: a road to the next service, fuel economy bars, photos, or a table. Each user has their own choice; the road is the default. Migration 0028 only adds one column.
- **Highlight color** under **Settings → Preferences**: ink, blue, teal, indigo, purple or magenta for buttons, the open tab, links and icons, in light and dark. Each user has their own; ink, today's look, is the default. Charts and warnings keep their colors. Migration 0032 only adds one column.
- A vehicle's **Schedule** tab has a list view, like Service and Upgrades.
- **Tires and wheels.** A tab on each vehicle keeps every tire: position, miles, tread, age and cost, front and rear of different sizes, seasonal sets in storage, and the wheels they are on. Rotate, swap or replace them in a few taps, with or without a service record. After three tread readings the app estimates when to replace them; that date, or the age check, is in the schedule and can send an alert. Migration 0029 only adds tables.
- **Issues.** Note a problem on a vehicle, with photos and a priority, and close it with the service that fixed it. High priority ones show on Home. Migration 0030 adds one table and one column.
- **Maintenance or repair.** Each service record says which it is, so something that broke is not mixed up with routine work. The service history has a label and a filter, and Insights and reports show the two costs apart. Logging the fix for an issue starts on Repair, and repairs imported from LubeLogger come in as repairs. Records from before count as maintenance until you change them. The service CSV export has a `repair` column, and for AI assistants `maintenance` costs no longer include `repairs`. Migration 0031 only adds one column.
- **Timeline.** A tab on Insights shows everything logged on a vehicle in date order, with filters. A chart above it shows the mileage over the years with a marker for each service, upgrade, tire change and issue; choose one to go to its entry. It has its own switch, and its own place in the menu while Insights is hidden.
- **Automatic backup before an upgrade.** When a new version is about to change the database, it first makes and checks a backup in your backup folder. If that fails, nothing is changed and the app says why. `DRIVESTEAD_UPGRADE_BACKUP=false` turns it off.
- Tires, Issues and Timeline can be hidden under **Admin → Features**. Hiding Tires also stops its line in the schedule and its alerts.
- CSV exports of tires, tread readings and issues.
- **Log service** on the Service page, beside Schedule service. Choose the vehicle and fill in the form.
- API: `complete_reminder_id` when adding a service record marks that scheduled service done; the dashboard has `last_12_months` beside `ytd`; the year in review says which year to open on (`default_year`).
- **A starting schedule for a new vehicle.** Tick oil and filter change, tire rotation or inspection as you add it. Nothing is ticked unless you tick it.

### Changed

- **Settings and Admin have a box for each subject**, with an icon and a line on what it is for. Your username, email address, password and passkeys are shown, and open in a small window to change them. Nothing was removed.
- Error messages are full sentences next to the field they are about, and the summary at the end of a form takes you to each one.
- Every page has its own title in the browser tab. With a keyboard or screen reader: tabs move with the arrow keys, dialogs start in the first field, and there is a link that skips to the content.
- A vehicle's overview has the same boxes as Home, and a bar that shows what its spending is made of.
- Home has a box for each section: next service, documents expiring, the year's spending, monthly cost, and fuel. The vehicles at the top take less room.
- `compose.yaml`, the examples and the guides now pull `drivestead/drivestead` from Docker Hub. The same signed image stays on GitHub; to keep using it, set `DRIVESTEAD_IMAGE=ghcr.io/drivestead/drivestead:latest`.
- **Mark done now logs the work.** It opens Log service, filled in for that scheduled service, so the work is in the history and the costs. To only move the date, as before, tap the link at the top of the form.
- **Home shows the last 12 months** for spending and fuel, so a new year doesn't start at zero. The year in review opens on last year until the new one has something in it.
- **Preferences are saved as you make each choice**; the Save button is gone. Service types and expense categories start closed.
- In long forms, Save stays at the bottom of the screen.
- On a phone a vehicle's tabs other than Overview have a one-line header, with the name and service status.
- A vehicle's first photo becomes its cover. A cover you chose stays.
- Vehicle tiles are shorter and mark a vehicle with something past due.
- On a vehicle's Schedule, services that are fine fold to one line. Open one for its details and buttons.
- Service records have buttons in words: Edit, Delete, Receipts and Warranty.
- Rarer actions sit under **More**: rotate, replace, swap and add on the Tires tab, and everything but Vehicle access for a user under **Admin**.
- Empty pages say what to do next, a saved service links to its record, and a changed preference says Saved beside it.
- The Expenses tab shows the last 12 months. The audit log names each action in words.
- Page titles are larger, and Settings and Backup have fewer boxes inside boxes.

### Fixed

- A number typed with a comma could be saved wrong: `1,200` became 1.20, and some amounts and mileages were left out. Commas and points are now read by the kind of field, and text that can't be read is shown as an error.
- The last price per gallon or liter on the fill-up screen looked already filled in. It is now a line you tap to use.
- Insights no longer compares with "$0.00" when there is nothing from the earlier period.
- The fuel economy alert is shorter on phones.
- The mouse shows a pointer over everything that can be clicked.
- One vehicle with unreadable data no longer stops the fuel economy alerts of the others.
- Undoing an import keeps a vehicle that has tires or issues by now.
- The Service page no longer offers Schedule service to someone who has no vehicle to schedule it on.
- Saving with no connection could replace the page with an error and lose what you had typed. The form now stays as it was.
- Being signed out while filling in a form lost it. A sign-in now covers the page, and your entries are there once you sign in as the same user. They stay only in that tab.
- A fill-up with too few amounts now names the fields it needs.

## [0.3.0] - 2026-12-28

**Upgrading from 0.2.0:** back up first. No new settings are required. Database migrations 0023 to 0025 run on start; they only add one column and some tables. AI assistants and app sign-in are off until an administrator turns them on.

### Added

- Release images are also published to Docker Hub as `drivestead/drivestead`: the same image as on GitHub, signed the same way.
- Admins can hide features nobody uses, for everyone, under **Admin → Features**: Insights, Reports, Upgrades, Expenses, Warranties, Documents and Photos. Nothing is deleted, and links, alerts, exports and backups keep working. This is not an access control.
- **Settings → Preferences** can hide archived vehicles. The Vehicles page keeps them under a closed **Archived** line, and Home and Service leave out what belongs to them. Their costs stay in the totals. Adds one column to the database (migration 0023).
- **AI assistants (MCP).** AI apps that support the Model Context Protocol can read your records and answer questions about them. Off by default, read-only, with its own kind of key that works nowhere else. See [AI assistants](docs/AI-ASSISTANTS.md). One small new table; existing data isn't touched.
- **Sign-in for cloud AI apps.** Claude, ChatGPT, the Gemini app and others that can't take a key can connect after you approve them in your browser. A separate switch, off by default. Connected apps are listed under **Settings → Security** and can be disconnected there. Adds four tables (migration 0025).

### Changed

- A new look for every page, in light and dark: the odometer and economy of the two vehicles you used last in a dark band at the top of Home, the next service and expiring documents in one panel, and plain sections instead of boxes. The typeface is Barlow, served by the app itself.
- On phones and tablets, Insights, Reports, Admin, light or dark, and Sign out are in the menu at the top right.
- The fuel log on phones groups fill-ups by month. Logs of more than 200 fill-ups show the first 200, with a button for the rest. The fill-up form has larger fields, one-tap vehicle and station buttons, and a Save button that stays in reach.
- A vehicle's **Spending (all time)** card now includes upgrades (installed and removed, not planned) and shows a total. The purchase price stays separate.
- In the installed app on a phone, pulling a page down from the top refreshes its data, with a small car on the way. The gap that opens has the header's color. Pages with forms, and browser tabs, are left alone.
- On the Service page, each vehicle's services are in a box of their own, under a strip with its photo and name. Tap the strip to fold it; it still says when something is due.
- **Past imports** in Settings is closed until you open it, and shows how many there are.
- The bottom of Home shows the address the app is connected to, or that it isn't connected.

### Fixed

- **Next service** no longer puts a vehicle first because of a rough estimate. After 90 days without a mileage reading (was 180), service dates are no longer estimated until a new one is logged, and the app says so.
- After an update, a tab left open loads the new version by itself instead of showing an error. This helps from the update after this one.
- Choosing a vehicle on the home page no longer blanks the page and jumps to the top.
- Dialogs have a name for screen readers, archived vehicles are easier to read, and fewer pages scroll sideways with enlarged text.
- Large amounts are no longer cut off on the monthly cost chart, nor the numbers beside the fuel economy chart when the averages are nearly the same.

## [0.2.0] - 2026-12-25

No database changes and no new required settings. If you copied `.env.example` from 0.1.0, check `DRIVESTEAD_TRUSTED_PROXIES` (see Changed).

### Added

- The import preview warns when fill-ups have an unrealistic price per gallon or liter, such as when volume and total are swapped. It never blocks the import.
- Emails to the account's owner when wrong passwords or codes lock the account, and when its password, two-factor method or email address changes. They go to verified addresses, need email to be set up and can't be turned off.

### Changed

- Report emails lead with headline figures and charts: where the money went, the last six periods and a bar per vehicle. They follow your mail app's dark mode where it allows. The report preview and history in the app show the same layout.
- Insights has charts: spending by month against the year before, spending by kind and by vehicle, how each station compares, and the price you paid over twelve months.
- A fill-up whose total doesn't match volume x price now asks you to check it, with **Save anyway**, instead of refusing it. Differences that rounding explains, such as a price typed to two decimals, save without asking. API clients get the code `total_confirm` and can send `confirm_total` to save.
- When you correct the volume or total of a saved fill-up, the price is worked out again.
- Security emails are sent in the background, so a slow mail server no longer holds up signing in.
- `.env.example` no longer trusts all of `172.16.0.0/12` as proxies. If you copied that value, set `DRIVESTEAD_TRUSTED_PROXIES` to your proxy's own network and check **Admin → Reverse Proxy** afterwards.

### Fixed

- Large fill-ups entered without a price could not be saved again after an edit.
- An error under one field no longer pushes it out of line with the fields beside it (fill-up and account settings).

## [0.1.0] - 2026-12-24

First public release.

### Added

- Release images for amd64 and arm64, signed so you can check they were built by this repository. See [Verify an image](docs/SETUP.md#verify-an-image).
- Admins need two-factor sign-in, a passkey sign-in or single sign-on to open the administration pages. `DRIVESTEAD_REQUIRE_ADMIN_2FA=false` turns this off.
- New passwords are refused when they are common or easy to guess. Existing passwords keep working.
- Warranties on a vehicle, a service record or an upgrade, ending on a date, a mileage or whichever comes first, with notices by email and push. They are included in the maintenance history PDF and as a CSV export.
- Search across all your vehicles.
- Settings → Preferences: email and push switches for service reminders, document expiry, warranties and (for admins) backup failures. Upgrading changes nothing that was already sent or turned off; warranty alerts follow your existing email setting, and backup push starts off.
- A list view for a vehicle's service history and upgrades, next to the cards. Each tab remembers its own choice in the browser.

### Fixed

- Signing in again in the same browser now ends the session it replaces.
- After a gap in odometer readings, yearly and report mileage count only the period's share of the distance, marked as an estimate.
- Repeated wrong passwords from one network no longer lock an account for everyone else. Attempts over IPv6 are counted per network rather than per address.
- On the Vehicles page, tiles are now all the same size; the Archived and Shared badges sit on the photo instead of beside the name.
- The list view shows photos in the same shape as the tiles, so a wide cover photo is no longer cut off at the sides.
- Importing a newest-first file, such as Fuelly's, no longer swaps fill-ups that share a date, which could give wrong fuel economy around a partial fill.
- Fuelly service exports can now be imported as service records; before, they were refused as not being a fuel-up export.
- Logging an old service record no longer moves a scheduled service backwards or marks a later one as done.
- When the connection drops during a save, the app now says it may have saved and reloads the list, instead of "Failed to fetch".

### Changed

- Signing out other devices, forgetting another trusted device and removing a passkey now ask for your password.
- Admin → Backup: local backups and cloud copies are each one card with their saved copies, cloud connection settings can be hidden, and Schedule and retention comes after both.
- Service history cards now have the same layout as upgrade cards, two across on wider screens.
- The fuel log has separate Odometer and Trip columns. Trip is the distance recorded for the fill-up, or the difference from the previous odometer reading.
- Internal names now say `drivestead`: settings start with `DRIVESTEAD_`, the program is `/drivestead`, and new backup files start with `drivestead-backup-`. `VET_` settings, `/vet` and old backups keep working.
- If you installed an earlier build, read [Upgrading from the old names](docs/SETUP.md#upgrading-from-the-old-names) before using the new `compose.yaml`: it uses new volume names.

### Added

- The audit log records fill-ups, services, vehicles and other records being added, changed and deleted. It can be filtered by kind, user, vehicle and text, and exported as CSV.
- Admins can choose how long the audit log is kept and set a maximum number of entries.
- Vehicles with photos, fill-ups with fuel economy, service records, upgrades and other expenses.
- Scheduled service and document reminders by email and push notification.
- Dashboard, insights, scheduled email reports and a maintenance history PDF.
- Vehicle documents, with offline copies on a phone.
- Sharing vehicles with other users.
- Import from Fuelly and LubeLogger, and CSV export.
- Passwords, two-factor codes, passkeys and single sign-on (OIDC and SAML).
- Scheduled, verified backups, with optional encrypted copies in S3-compatible storage.
