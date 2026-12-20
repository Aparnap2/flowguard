# Foundation Capability

## ADDED Requirements

### Requirement: Fail-fast configuration

The system SHALL read all configuration from environment variables, apply
documented defaults, and refuse to start when required configuration is missing
or invalid. Errors SHALL name the offending variable and the reason.

#### Scenario: Missing database URL
- **WHEN** `FLOWGUARD_DATABASE_URL` is unset
- **THEN** startup fails with an error naming the variable and exits non-zero

#### Scenario: Weak secret in production
- **WHEN** `FLOWGUARD_ENV=production` and `FLOWGUARD_SESSION_SECRET` is shorter than 32 bytes
- **THEN** startup fails and no listener is opened

#### Scenario: Invalid duration
- **WHEN** a duration variable contains a non-duration value
- **THEN** startup fails naming the variable and the invalid value

### Requirement: Session authentication

The system SHALL authenticate operators with email and password using bcrypt
(cost 12), issue opaque session tokens stored only as SHA-256 hashes, and set
`HttpOnly`, `SameSite=Lax` cookies (plus `Secure` in production). A new token
SHALL be minted on every successful login.

#### Scenario: Successful login
- **WHEN** an active user submits the correct password with a valid CSRF token
- **THEN** a session row is created, a cookie is set, and the user is redirected to the dashboard

#### Scenario: Unknown user does not leak existence
- **WHEN** an unknown email is submitted
- **THEN** the response is indistinguishable in message and status from a wrong password, and a password hash comparison still occurs

#### Scenario: Session fixation prevented
- **WHEN** a user logs in while already holding a session cookie
- **THEN** the previous session token is invalidated and a new token is issued

#### Scenario: Expired session rejected
- **WHEN** a request presents a cookie whose session is expired or revoked
- **THEN** the session is rejected and the user is redirected to login (or receives 401 for HTMX requests)

### Requirement: CSRF protection

Every state-changing request (non-GET/HEAD/OPTIONS) SHALL require a signed
double-submit CSRF token that verifies against the session and matches the
cookie, compared in constant time.

#### Scenario: Missing token rejected
- **WHEN** a POST is submitted without a CSRF field
- **THEN** the request is rejected with 403 and the action does not occur

#### Scenario: Tampered token rejected
- **WHEN** the HMAC signature of the submitted token does not verify
- **THEN** the request is rejected with 403

#### Scenario: Cross-session token rejected
- **WHEN** a token minted for another session is submitted
- **THEN** the request is rejected with 403

### Requirement: Login throttling

The system SHALL limit repeated failed login attempts per client IP and per
email, and SHALL audit failures without recording passwords.

#### Scenario: Attempts over the limit
- **WHEN** a client exceeds the configured attempts within the window
- **THEN** further attempts are rejected with 429 until the window resets

### Requirement: Audit trail

The system SHALL record security-relevant actions in an append-only audit table
in the same transaction as the action. Audited actions include login success and
failure, logout, user creation, activation changes and role changes.

#### Scenario: Failed login audited
- **WHEN** a login attempt fails
- **THEN** an audit event records action, IP, request ID and a generic reason, and contains no password or token

#### Scenario: Audit is append-only
- **WHEN** the application attempts to update or delete an audit row
- **THEN** the database rejects the operation for the application role

### Requirement: Role-based authorization

The system SHALL authorize every request server-side according to the user's
role (`owner`, `admin`, `member`, `viewer`), independently of what the UI shows.

#### Scenario: Viewer cannot manage users
- **WHEN** a `viewer` requests the users page or submits a user change
- **THEN** the request is rejected with 403

#### Scenario: Anonymous access to dashboard
- **WHEN** an unauthenticated request targets a protected page
- **THEN** it is redirected to login (HTML) or receives 401 (HTMX request)

### Requirement: Server-rendered dashboard

The system SHALL render the UI server-side from templ components compiled into
the application binary with embedded static assets, support HTMX partial
updates, and set strict security headers including a self-only
Content-Security-Policy.

#### Scenario: System status partial
- **WHEN** an authenticated HTMX request targets the status partial
- **THEN** a fragment is returned without the page layout

#### Scenario: Security headers present
- **WHEN** any page is served
- **THEN** the response includes CSP, `X-Content-Type-Options`, `X-Frame-Options`, and `Referrer-Policy`

### Requirement: Health, readiness and metrics

The system SHALL expose liveness, readiness and Prometheus-format metrics
endpoints. Readiness SHALL fail when PostgreSQL is unavailable.

#### Scenario: Database unavailable
- **WHEN** the database cannot be reached
- **THEN** `/readyz` returns 503 while `/healthz` still returns 200

#### Scenario: Metrics format
- **WHEN** `/metrics` is scraped
- **THEN** the body is valid Prometheus text exposition including request counters and build info

### Requirement: Versioned migrations

The system SHALL apply embedded, versioned SQL migrations under an advisory lock
and SHALL refuse to start when the database schema is newer than the binary.

#### Scenario: Fresh database
- **WHEN** the application starts against an empty database with auto-migrate enabled
- **THEN** all migrations apply and the application becomes ready

#### Scenario: Schema newer than binary
- **WHEN** the recorded schema version exceeds the highest embedded migration
- **THEN** startup aborts with a clear error

### Requirement: Bootstrap owner

The system SHALL create the initial owner account from environment variables
only when no owner exists, and SHALL reject weak bootstrap passwords in
production.

#### Scenario: First start
- **WHEN** no owner exists and bootstrap variables are valid
- **THEN** an owner account is created and the credentials are never logged

#### Scenario: Owner already exists
- **WHEN** an owner exists and bootstrap variables are set
- **THEN** no account is created or modified

### Requirement: Hardened deployment

The system SHALL ship a Docker Compose deployment with PostgreSQL, healthchecks,
a named volume, a non-root application container, a read-only root filesystem and
no added Linux capabilities.

#### Scenario: One-command start
- **WHEN** an operator runs the documented Compose command with a valid `.env`
- **THEN** both services start, the app becomes healthy, and the login page is served

### Requirement: Bounded resources

The system SHALL enforce HTTP timeouts, a request body size limit, bounded
database connections and a graceful shutdown timeout.

#### Scenario: Oversized request
- **WHEN** a request body exceeds the configured limit
- **THEN** the request is rejected and no partial state is committed

#### Scenario: Graceful shutdown
- **WHEN** the process receives SIGTERM
- **THEN** it stops accepting connections, drains in-flight requests within the timeout, and closes the pool
