# Security policy

## Reporting a vulnerability

Please report security issues privately through GitHub's **Report a vulnerability** button on this repository's Security tab. Don't open a public issue.

Include:
- the affected version or commit
- steps to reproduce
- the impact you expect

You should get an acknowledgment within a week.

## Supported versions

Only the latest release receives security fixes.

## How Drivestead protects data

- Argon2id password hashing, two-factor codes or passkeys (required for the administration pages by default), a list of common passwords that are refused, and lockouts on repeated failures.
- Server-side sessions, `HttpOnly` cookies, CSRF tokens with origin checks, and a strict Content Security Policy.
- Every query is scoped to what the signed-in user may see. Uploads are re-encoded before they are stored.
- Stored secrets are sealed with AES-256-GCM.
- The container runs as a non-root user with a read-only filesystem and no Linux capabilities.

## Running it safely

- Put it behind a TLS-terminating reverse proxy and don't publish its port directly. See [docs/SETUP.md](docs/SETUP.md) and [docs/REVERSE-PROXY.md](docs/REVERSE-PROXY.md).
- Turn on two-factor sign-in for every account. Admins need it, or a passkey, to open the administration pages.
- Keep backups somewhere else too, and encrypt them.
- Update to the latest release.
