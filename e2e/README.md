# Browser click-through tests

Drives a real headless browser through a throwaway Drivestead with made-up data,
at desktop (1280x800) and phone (Pixel 7) sizes. It is meant to run on the
server that hosts Drivestead, not in GitHub Actions.

```sh
./e2e/run.sh              # test the image the live "drivestead" container runs
./e2e/run.sh drivestead:local    # test another image already on this machine
./e2e/run.sh --purge      # delete the test-runner image
```

Needs only Docker, and access to Docker as the current user.

## What it covers

First-run setup, sign out and in (and a wrong password), adding vehicles,
two fill-ups and the fuel economy they produce, a service record, a photo
upload, a document with a file, sharing one vehicle with a second user, that
user seeing only the shared vehicle and being refused the admin pages and
API, a report, insights, the history PDF, the notification settings, adding
and using a passkey (with Chromium's pretend authenticator), "Back up now", the System page and its integrity check, the
Reverse Proxy page, and that the main pages load. It fails on script errors,
CSP violations, server errors, and (on the phone size) sideways scrolling.

Not covered: email, delivering a push notification, cloud (S3) backups, OIDC/SAML, restore (the restore test
is separate), Safari, and a real phone.

## How it stays away from the live site

- Each screen size gets a fresh Drivestead whose `/data` and `/backups` are in
  memory. Nothing is mounted from the host, and no secrets or SMTP settings
  are passed in. The only thing read from the live container is its image ID.
- That Drivestead has no network except loopback, and the browser shares it, so
  neither has a route to the internet or the live site. No port is published.
- Passwords are random for each run.
- Containers are labelled `drivestead-e2e` and removed when the script ends,
  including on Ctrl-C or a dropped SSH session.

Building the test runner does need the internet (browser image and one npm
package). Only the tests themselves are cut off.

## Resources

| | Limit | Seen in testing |
|---|---|---|
| Browser container | 768 MB, 0.8 CPU | 520 to 768 MB peak, counting file cache |
| App container | 320 MB, 0.5 CPU | 190 to 220 MB peak |
| Whole machine | | up to about 800 MB used during a run |

Both containers have lower CPU priority than normal ones and are first in
line if the machine runs out of memory. The script refuses to start with less
than 800 MB available, and only one run can go at a time. 512 MB is too
little for the browser.

Disk: the runner image takes about 4 GB. The first run downloads it; later
runs reuse it. `--purge` removes the image (Docker's build cache may keep
some layers until `docker builder prune`).

Settings, all optional: `DRIVESTEAD_E2E_IMAGE`, `DRIVESTEAD_E2E_RUNNER_MEM`,
`DRIVESTEAD_E2E_APP_MEM`, `DRIVESTEAD_E2E_MIN_AVAILABLE_MB`, `DRIVESTEAD_E2E_TIMEOUT` (seconds per
screen size, default 720).

## When it fails

The script prints which step failed and leaves a screenshot, a page snapshot
and the app's log under `e2e/results/`.

## Keeping it up to date

The tests find things by their on-screen labels, so renaming a button or tab
means updating `tests/app.spec.js`. `@playwright/test` in `package.json` and
the image tag and digest in `Dockerfile` must be the same version. Change both
together, and `RUNNER_IMAGE` in `run.sh`.

## Test-only dependency

[`@playwright/test`](https://playwright.dev), run from Microsoft's official
Playwright image. It is widely used and maintained, and the image ships the
matching browser, so nothing is installed on the server itself. None of it is
part of the Drivestead image.
