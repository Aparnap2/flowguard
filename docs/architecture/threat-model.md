# FlowGuard — Threat Model

Scope: the FlowGuard Go application, its PostgreSQL database, the Docker
Compose deployment, and the n8n integration surface (public API only).
Out of scope: the security of the customer's n8n instance itself (except where
FlowGuard's integration could weaken it) and the customer's reverse proxy.

## 1. Assets

| Asset | Impact if compromised |
| --- | --- |
| Operator credentials / sessions | Full control of monitoring and recovery actions |
| n8n API keys (M2) | Read access to workflows/executions; potentially workflow modification if the key is over-scoped |
| Execution evidence | Customer business data, PII |
| Audit log | Loss of accountability |
| Recovery authority | Could trigger irreversible business effects (payments, emails) |
| Availability of monitoring | Blindness during incidents |

## 2. Trust boundaries

1. Browser ↔ FlowGuard (untrusted input; CSRF, XSS, session theft).
2. FlowGuard ↔ PostgreSQL (credential + network boundary).
3. FlowGuard ↔ n8n (customer-controlled, semi-trusted API; SSRF and data
   integrity boundary).
4. FlowGuard ↔ optional LLM judge provider (M5; external HTTP, bounded
   contract, never on the critical path).
5. Operator ↔ deployment (env vars, secrets, image supply chain).

## 3. STRIDE analysis

| Threat | Vector | Mitigation | Residual |
| --- | --- | --- | --- |
| **Spoofing** | Credential stuffing / password spraying | bcrypt-12, per-IP+per-email rate limiting, audit, generic errors | Shared NAT can throttle legitimate users; mitigated by per-email bucket |
| Spoofing | Session theft via XSS | CSP, auto-escaping, `HttpOnly`+`SameSite=Lax` cookies, short TTL | Compromised browser remains a risk |
| **Tampering** | CSRF on state-changing actions | Signed double-submit token, `SameSite`, origin checks | Subdomain takeover of the same site could bypass `SameSite`; CSP limits impact |
| Tampering | SQL injection | Parameterized pgx queries, sqlc-generated SQL | Low |
| Tampering | Malicious webhook payload (M2) | Schema validation, size limits, quarantine | Low |
| **Repudiation** | Operator denies an action | Append-only audit log with actor, IP, request ID | DB admin can still alter data; document DB-level controls |
| **Information disclosure** | Secrets in logs | Redaction helpers, no credential fields in log calls, code review | Third-party panic traces could leak; recovered middleware logs stack only at debug |
| Information disclosure | Stored XSS from workflow names/payloads | templ contextual escaping, no raw HTML, CSP | Low |
| Information disclosure | Over-broad n8n API key | Documented least-privilege key; only required scopes; never log key | Customer may still grant admin key |
| Information disclosure | Evidence payloads copied indiscriminately | Metadata-first policy, opt-in encrypted blobs, retention limits | Operator misconfiguration |
| **Denial of service** | Login flood | Rate limiting, bounded request body, timeouts | Single-instance memory limiter; document external rate limiting |
| Denial of service | Huge payloads / slow clients | `MaxBytesReader`, read/write/idle timeouts, connection limits | Low |
| Denial of service | n8n outage causing retry storms | Bounded retries, backoff+jitter, circuit breaker state, pause integration | n8n-side retry policies are out of FlowGuard's control |
| **Elevation of privilege** | Role confusion | Server-side authorization per request, explicit role checks, tests per role | Low |
| Elevation of privilege | SSRF to cloud metadata via instance URL | URL scheme allow-list, redirects disabled, metadata/link-local/multicast blocked at resolve and dial time, env proxy disabled | Operators can still point at internal services by design; documented |
| Elevation of privilege | Container escape | Non-root, read-only rootfs, dropped caps, no privileged mode | Host compromise remains out of scope |
| Elevation of privilege | Malicious LLM judge provider | Optional, bounded Go interface, off by default, no DB credentials | Requires network policy from operator (documented) |

## 4. Abuse cases specific to the domain

| Abuse case | Consequence | Control |
| --- | --- | --- |
| Replay of an execution with non-idempotent side effects | Duplicate emails, charges, orders | Replay safety classification; Class 3 requires human approval; audit |
| Treating `unknown` as `failed` | Double charge / duplicate record | `unknown` is terminal until reconciled; explicit reconciliation step |
| Ingesting a forged execution event | False operational picture | API-key authenticated source (M2), per-instance scoping, dedupe |
| Deleting evidence to hide a failure | Loss of accountability | Append-only audit; retention policy; DB backups |
| Using FlowGuard as an open proxy to internal networks | Internal recon | SSRF controls, explicit allow-list, admin-only instance creation |

## 5. Assumptions

- The deployment is single-tenant per installation in M1–M4.
- TLS is terminated by a reverse proxy the operator controls.
- The PostgreSQL instance is not exposed publicly.
- Operators use least-privilege n8n API keys.

## 6. Verification

- Authorization tests per role in CI.
- CSRF tests (missing, wrong, cross-session tokens).
- SSRF tests with a local HTTP server and blocked address ranges (M2).
- `govulncheck` and dependency review in CI.
- Security review checklist in `docs/test-strategy.md` §Security.
