# Security plan

my-home controls lights, covers (including garage doors), climate, and scripts, shows camera snapshots, and spends AI provider credit. Until now it has had no login: anyone who could reach port 8080 could do all of that. This plan puts my-home on the internet safely through Cloudflare Tunnel, with its own user accounts.

It lands in four pull requests. **Do not route a public hostname to my-home until PR 2 is merged**, unless a Cloudflare Access application protects it in the meantime.

## Already in place

- Every route that changes something refuses requests from other sites (`http.CrossOriginProtection`). The voice WebSocket checks its origin.
- Dashboards and tasks may act only on allowlisted services and entities. Dashboard pictures are limited to `dashboard.allowed_pictures`.
- Request and response bodies are size-limited.
- `.env` and the database are readable only by their owner and are not committed.
- The image is distroless and runs as UID 65532. Release actions are pinned to commit SHAs, and the Docker Hub token is scoped to one repository.

## PR 1: ready for the tunnel ([#21](https://github.com/prasenjit-net/my-home/pull/21))

- **Host check.** The server answers only to `app.url`'s host, `localhost`, IP addresses, private names (`.local`, `.home.arpa`, `.internal`, `.localhost`), and `server.allowedHosts`. Other hosts get 421. This stops DNS rebinding, where a hostile page rebinds its own domain to a LAN address and passes the same-origin checks. IP addresses and private names cannot be registered in public DNS, so a wall tablet at `http://192.168.1.20:8080` keeps working. `/livez` answers at any host.
- **Client address.** `middleware.RealIP`, which believed `X-Forwarded-For` from anyone, is replaced. `server.clientIPHeader` (`CF-Connecting-IP`) is believed only from `server.trustedProxies`. Login rate limits in PR 2 depend on this.
- **Security headers.**
  - A Content Security Policy that allows only same-origin scripts, styles, and connections, and blocks framing by other sites (`frame-ancestors 'none'`). It is left out in development, because Vite injects inline scripts.
  - `nosniff`, `Referrer-Policy: same-origin`, and `X-Frame-Options: DENY`.
  - A Permissions-Policy that allows the microphone but not the camera or location.
  - HSTS when `app.url` is HTTPS.
- **No shared caching.** API responses default to `Cache-Control: no-store`. Handlers that may be cached mark themselves `private`.
- **Deployment.** `docker-compose.yml` runs my-home and `cloudflared` on a private network, read-only, with no capabilities and no published port. The tunnel token is kept in `cloudflared.env`, out of my-home's environment.

## PR 2: login (server and UI together) ([#22](https://github.com/prasenjit-net/my-home/pull/22))

The server half alone would lock the UI out, so both halves ship together.

### Roles

| | user | admin |
| --- | --- | --- |
| Dashboards: view, control within allowlists, cameras | ✓ | ✓ |
| Agent, by text and voice, including tasks it creates | ✓ | ✓ |
| Tasks: view, pause, resume, cancel | ✓ | ✓ |
| Own account: change password, list and end sessions | ✓ | ✓ |
| Manage users (PR 3) | | ✓ |

### Data

A new `internal/auth` package uses the same SQLite file as tasks, so one file still holds everything to back up. It keeps its own migration table.

- `users`: `id`, `username` (unique, case-insensitive), `display_name`, `password_hash`, `role` (`admin` or `user`), `disabled`, `must_change_password`, `created_at`, `updated_at`, `password_changed_at`.
- `sessions`: `id` (SHA-256 of the token; the token itself is never stored), `user_id`, `created_at`, `last_seen_at`, `expires_at`, `ip`, `user_agent`.

### Login and sessions

- Passwords are hashed with argon2id (`golang.org/x/crypto`) and must be at least 12 characters. A login for an unknown username still checks a dummy hash, so response time does not reveal which usernames exist.
- The session cookie:
  - is HttpOnly and SameSite=Lax. Lax rather than Strict, so links from notifications open signed in.
  - is named `__Host-my_home_session` and Secure over HTTPS: directly, or through a trusted proxy whose `X-Forwarded-Proto` (or `CF-Visitor`) says `https`. Over plain HTTP on the LAN, where browsers refuse to set a Secure cookie, it is `my_home_session`.
  - stays valid while used at least every 30 days, for at most 90 days, so wall tablets stay signed in.
- Changing your password ends your other sessions. Disabling a user ends all of theirs (PR 3).
- Failed logins back off per username and per client address. A Cloudflare WAF rate-limiting rule on `POST /api/auth/login` adds another limit.
- The cross-origin check moves from individual routes to every non-GET request under `/api`, including login.

### First admin

The first admin is created only from the command line. A web page offering to create the first admin would let the first stranger to visit through the tunnel take the house.

```bash
my-home user add <name> --admin        # prompts for the password without echo
my-home user reset-password <name>
docker exec -it my-home my-home user add <name> --admin
```

Until an admin exists, the login page says which command to run.

### API

- Public: `POST /api/auth/login`, `GET /api/auth/me` (401 with `needs_admin` when no one is signed in), and `GET /api/dashboards/manifest`, which browsers fetch without cookies for **Add to Home Screen**. Outside the API, `/livez` and the UI's files are public too.
- Signed in:
  - `GET /api/auth/me`
  - `POST /api/auth/logout`
  - `POST /api/auth/password`
  - `GET /api/auth/sessions`
  - `DELETE /api/auth/sessions/{id}`
- Every other `/api` route, including the home stream, pictures, the voice WebSocket, the Agent, and tasks, sits behind `requireUser`.

### Changes to existing code

- The Agent's `my_home_agent` cookie is removed. Agent sessions, and the tasks they create, are owned by the signed-in user's ID. This affects `internal/agent/http.go` and `internal/voice/handler.go`. Existing tasks keep their old random owner IDs.
- Tasks say who created them: "you", another user's display name, or "someone else" for an old task or an account that is gone.
- Each person may keep 4 Agent sessions open, and send a burst of 20 turns, typed or spoken, that then refills at one every 10 seconds.

### UI

- A sign-in page, shown at whatever address was opened, so the app returns there after sign-in. An auth provider loads `/api/auth/me`, and any API call refused with 401 brings the sign-in page back. Kiosk routes (`/d/:slug`) need a session too.
- **Settings › Account**, to change the password and end sessions.
- Someone signed in with a temporary password (`must_change_password`) sees only a page to choose a new one. PR 3 sets temporary passwords. The page is already in place.
- The signed-in user's name and a sign-out button sit at the foot of the navigation.

## PR 3: user management ([#23](https://github.com/prasenjit-net/my-home/pull/23))

- **Admin API**, behind `RequireAdmin`:
  - `GET` and `POST /api/users`. The list includes each person's last use and how many devices they're signed in on.
  - `PATCH /api/users/{id}` (role, display name, disabled)
  - `POST /api/users/{id}/password`, which sets a temporary password and signs the person out everywhere
  - `DELETE /api/users/{id}`
  - `DELETE /api/users/{id}/sessions`
- **Rules**, checked in one transaction:
  - No one can demote, disable, or delete the last active admin.
  - Admins cannot disable or delete themselves.
  - Disabling someone ends their sessions. Changing a role doesn't need to, because every request reads the role afresh.
- **Temporary passwords.** A new account starts with a temporary password, as does one an admin resets. Until the person replaces it, every API route except `/api/auth/*` answers 403 with `must_change_password`, and the UI shows only the page to choose a new one.
- **Open requests end with their session.** A long-lived request, such as a dashboard's stream or a voice conversation, checks its session every 30 seconds. It stops once the session ends: signed out, ended from another device, the person disabled or deleted, or a temporary password set.
- **The People page**, listed in the navigation for admins only. It shows each person's role, status, and last use. From it, an admin can:
  - add someone, getting a generated temporary password to pass on
  - change a name or role
  - reset a password, sign someone out everywhere, disable or enable them, or delete them

  The server enforces the rules whatever the UI shows.
- **Audit log.** Each sign-in and each change to an account is logged with who did it.

## PR 4: tighten

- **Home Assistant token.** After connecting, my-home asks Home Assistant whose token it holds (`auth/current_user`). If that user is an administrator or the owner, the server logs a warning, `/api/home-assistant/status` reports `token_is_admin`, and admins see a warning on the Tasks pages. README says how to make a non-admin user for the token. my-home can't create that user for you.
- **Garage doors.** A pattern like `cover.*` also matches garage doors, whatever the entity is named. Narrowing `dashboard.allowed_entities` depends on each home's entity names, so instead the new `dashboard.blocked_device_classes` (default `[garage, gate, door]`) refuses a dashboard call on any entity with one of those device classes, whatever the patterns allow. Until the state cache is synced, the class can't be checked, so dashboard calls get 503. The setting applies to dashboards only; tasks keep their own allowlist.
- **CI.** `govulncheck` (pinned) and `npm audit --omit=dev --audit-level=high` run on every push and pull request. Dependabot opens weekly grouped updates for Go modules, npm, the pinned actions, the base image, and `cloudflared`.
- **Releases.** GoReleaser writes an SPDX SBOM for each archive with syft, and signs `checksums.txt` and the images with keyless cosign through GitHub's OIDC token (`id-token: write`). Images keep their SBOM attestations from `dockers_v2`. README says how to verify.

## Decisions

- **Usernames, not email addresses.** my-home sends no email. An admin sets a temporary password, and the user must change it on first login.
- **Passwords first.** Passkeys can be added later as a second way to sign in.
- **Both roles manage tasks.** Restricting pause, resume, and cancel to admins or to a task's owner would be a small change later.
- **Login lives in my-home.** It does not rely on Cloudflare Access alone, so it still protects anyone who reaches port 8080 directly, such as on the LAN. Access is the stopgap until PR 2 lands, and can stay as an extra layer afterwards.
