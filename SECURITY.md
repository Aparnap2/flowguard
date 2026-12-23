# Security Policy

## Reporting a Vulnerability

Please do **not** open a public GitHub issue for security vulnerabilities.

Instead, report vulnerabilities privately to the maintainers via GitHub Security Advisories on this repository (`https://github.com/Aparnap2/flowguard/security/advisories/new`).

Include:

- A description of the issue and its potential impact.
- Steps to reproduce (or a minimal proof of concept).
- Affected commit or version.

## Scope & Security Model

FlowGuard enforces:

- Encrypted n8n API credentials at rest (AES-256-GCM, AAD-bound to instance ID).
- SSRF resolve-then-dial protections on outbound n8n HTTP requests (metadata/link-local/multicast blocked; redirects blocked; env proxies disabled).
- bcrypt password hashing, SHA-256 hashed opaque session tokens, signed double-submit CSRF tokens, and login rate limiting.
- Role-based access control (`owner`, `admin`, `member`, `viewer`) and append-only `audit_events`.
- Parameterized SQL via `pgx`/`sqlc`, contextual HTML escaping via `templ`, CSP headers, and bounded request/payload sizes.

See [docs/architecture/security.md](docs/architecture/security.md) and [docs/architecture/threat-model.md](docs/architecture/threat-model.md) for full details.

## Out of Scope / Honest Limitations

- FlowGuard is **not** certified for SOC 2, ISO 27001, or PCI-DSS, and has not yet undergone an independent external security audit.
- Automated encryption-key rotation workflows (`FLOWGUARD_ENCRYPTION_KEY`), off-host encrypted backup automation, and automated retention/cleanup jobs are **not yet implemented**.
- Read-only external state verification (M8), cross-system consistency (M9), and explicit opt-in compensation (M10) are implemented at the domain/storage/service layers, but provider-specific production adapters and production RPO/RTO SLAs remain operator responsibilities.
- Operators are responsible for TLS termination, PostgreSQL backups, encryption key management (`FLOWGUARD_ENCRYPTION_KEY`), and host security.
