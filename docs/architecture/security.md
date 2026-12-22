# FlowGuard — Security Model

## 1. Principles

Least privilege · fail closed · no secrets in logs · explicit authorization for
security-sensitive actions · secure defaults · minimal dependency surface.

## 2. Authentication

- **Local accounts only** in M1. Email (case-insensitive, unique) + password.
- Passwords hashed with **bcrypt cost 12**. Never reversible, never logged.
- Minimum password length 12; no maximum below 72 bytes (bcrypt limit is
  rejected explicitly, not truncated).
- Login responses do not reveal whether an account exists: unknown users still
  incur a bcrypt comparison against a dummy hash, and the error message is
  identical.
- **Sessions:** opaque 256-bit random token in an `HttpOnly`, `SameSite=Lax`
  cookie; `Secure` enforced in production (and whenever `FLOWGUARD_BASE_URL` is
  `https`). Only the SHA-256 hash is stored. Sessions expire (default 12 h) and
  slide on activity (default 30 min idle).
- **Session fixation:** a new token is minted on every successful login and on
  logout the row is deleted.
- **Rate limiting:** per-IP and per-email login throttling with exponential
  backoff after repeated failures; failures are audited.
- **CSRF:** signed double-submit cookie. Every state-changing request requires a
  token whose HMAC verifies against the session-bound secret and matches the
  cookie, compared in constant time.
- **Bootstrap:** the initial owner is created from
  `FLOWGUARD_BOOTSTRAP_ADMIN_EMAIL` / `..._PASSWORD` only when no owner exists;
  a weak or missing password prevents bootstrap in production.

## 3. Authorization

Roles: `owner` > `admin` > `member` > `viewer`.

| Capability | owner | admin | member | viewer |
| --- | --- | --- | --- | --- |
| View dashboard/executions | ✅ | ✅ | ✅ | ✅ |
| Manage contracts/tests (M3) | ✅ | ✅ | ✅ | — |
| Register/pause n8n instances (M2) | ✅ | ✅ | — | — |
| Approve recovery (M4) | ✅ | ✅ | — | — |
| Manage users | ✅ | ✅ | — | — |
| Change instance credentials | ✅ | — | — | — |

Authorization is checked **server-side on every request**; UI hiding is not a
control. M1 exposes user management to `owner`/`admin` only.

## 4. Secrets

- All configuration via environment variables. No secrets in the repository.
- `.env` is git-ignored; `.env.example` contains placeholders only.
- n8n API keys (M2) are encrypted at rest with a key derived from
  `FLOWGUARD_ENCRYPTION_KEY` (AES-256-GCM, random nonce per record). Only the
  last four characters are ever displayed.
- Secrets are redacted in logs and error messages; structured logging helpers
  never accept raw credential fields.
- Session tokens, CSRF tokens, API keys and passwords never appear in URLs.

## 5. Transport & headers

- TLS terminated by the operator's reverse proxy; `Secure` cookies and HSTS
  recommended (documented in `OPERATIONS.md`).
- Response headers: `Content-Security-Policy` (self only, no inline scripts),
  `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`,
  `Referrer-Policy: same-origin`, `Permissions-Policy` minimal.
- Request body size limits and read/write timeouts on the HTTP server.
- No CORS headers are emitted; the UI is same-origin only.

## 6. Input handling

- All form/query input validated and bounded before use.
- SQL is parameterized only; no string-built queries.
- Templates are templ components with contextual auto-escaping; no raw HTML
  on user data.
- SSRF protection for the n8n client: URL scheme allow-list (`http`/`https`),
  redirects disabled, metadata/link-local/multicast ranges blocked while
  loopback and private ranges stay allowed for self-hosted n8n, dial-time
  address re-check, environment proxies disabled, bounded response size and
  explicit timeouts.
- JSON payloads are size-limited and schema-validated.

## 7. Database

- Application connects as a non-superuser role with only the privileges it needs.
- Migrations may run as the same role (owner of its schema) or a dedicated
  migration role.
- Append-only tables (`audit_events`) have no `UPDATE`/`DELETE` grants.
- Parameterized queries only; `pgx` extended protocol.

## 8. Supply chain

- Dependencies pinned (`go.sum`), minimal, reviewed on addition.
- `govulncheck` in CI.
- Container images built from pinned base images; run as non-root with
  `no-new-privileges`, dropped capabilities and a read-only root filesystem.
- No auto-update mechanism in M1.

## 9. Logging & audit

- Audit events for: login success/failure, logout, user create/disable, role
  change, instance credential change, recovery approval (M4).
- Logs contain request ID, actor ID, action and outcome — never passwords,
  tokens, API keys or payload bodies.
- Audit rows are written in the same transaction as the action they describe.

## 10. Reporting a vulnerability

Open a private security advisory on GitHub. Do not open a public issue.
