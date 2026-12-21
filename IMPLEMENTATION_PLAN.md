# IMPLEMENTATION_PLAN.md — FlowGuard Master Execution Checklist

_Last updated: 2026-12-20 by agent_

## Goal

Deliver FlowGuard: a self-hosted, Go-only reliability and maintenance control
plane for customer-owned n8n. It verifies whether business processes actually
completed correctly — not merely whether an n8n workflow executed.

**Source of truth:** no external task tracker is configured, so this file is the
task source of truth. One task per iteration; no feature is marked complete
without evidence (tests, logs, smoke run, or recorded experiment). Parallel
work is delegated only across disjoint file ownership.

## Verified baseline (2026-12-20)

| Evidence | Result |
| --- | --- |
| `go test ./...` | PASS — config, auth, observability, web/templ rendering, evaluator |
| `make fmt-check` / `go vet ./...` / `golangci-lint run` | PASS — 0 issues (golangci-lint v2.16.0) |
| PostgreSQL integration tests | PASS before templ migration; rerun required after migration (`make test-integration`) |
| Compose smoke (`make up`) | PASS — image rebuilt, app healthy, `/healthz` 200, `/readyz` 200, `/metrics`, login 303 → dashboard/users/settings/partial verified |
| n8n integration spike | DONE (2026-12-20) — `n8nio/n8n:3.4.3` at `http://127.0.0.1:5678`; report `/tmp/opencode/m2_n8n_spike.md`: `X-N8N-API-KEY` auth, `{"data","nextCursor"}` envelopes, per-resource cursor formats, status enum, no push API (polling only), no rate-limit headers observed, tags need extra scopes |
| n8n code (M2) | client + SSRF guard + AES-256-GCM secret box + instances/workflows/executions persistence + sync service implemented with unit tests; web UI wiring pending |
| Local `.env` | exists, ignored, mode 0600; secrets never committed or printed |
| Git | `main` pushed (d80b3eb); M2 work on `feat/m2-n8n-integration` (pushed) |
| OpenSpec | `openspec validate add-foundation-m1 --strict` previously clean; still contains Python/html-template wording → alignment pending |

## Master Execution Checklist

### 1. Product definition and scope

- [x] Define FlowGuard's target user and first use case (`docs/product.md` §3)
- [x] Document the problem FlowGuard solves (`docs/product.md` §1)
- [x] Define the product boundary: reliability layer around customer-owned n8n (`docs/product.md` §1)
- [x] Confirm what FlowGuard will not do (no workflow editor replacement) (`docs/product.md` §9)
- [x] Define the core lifecycle: Test → Observe → Verify → Diagnose → Recover → Report (`docs/product.md` §1)
- [x] Define the difference between an n8n execution and a business operation (`docs/domain-model.md` §2)
- [x] Define the Workflow Contract concept (`docs/product.md` §5)
- [x] Define what constitutes a verified business outcome (`docs/domain-model.md` §4)
- [x] Define the MVP scope and explicit non-goals (`docs/product.md` §9)
- [x] Identify which capabilities n8n already provides natively (`docs/product.md` §2)
- [ ] Verify n8n API capabilities, version compatibility, and licensing assumptions (spike in progress)
- [ ] Document product risks and unresolved assumptions (partially in `docs/product.md` §11 / `docs/research.md`)

### 2. Architecture and technical foundation

- [x] Go-only implementation. No Python runtime or evaluator (`internal/evaluator`, Go evaluator interface)
- [x] Modular monolith; one deployable binary (`cmd/flowguard`, `internal/`)
- [x] Go HTTP server and routing (`chi/v5`, `internal/web`)
- [x] HTMX-based UI; no separate SPA (`web/templates/*.templ`, vendored HTMX 2)
- [x] PostgreSQL persistence (`migrations/0001_init.sql`)
- [x] pgx + sqlc database access (`internal/storage`, `sqlc.yaml`)
- [x] Goose database migrations (embedded, advisory lock)
- [x] River for background jobs (`internal/jobs`: periodic fan-out sync every minute, per-instance and fan-out workers, River migrations applied at startup, graceful start/stop)
- [x] Job retry and failure-state policy (MaxAttempts 3, 3-minute job timeout, idempotent upsert workers; dead-letter inspection pending)
- [x] Structured logging using `slog` (`internal/observability`)
- [x] Configuration through environment variables (`internal/config`)
- [x] Health and readiness endpoints (`/healthz`, `/readyz`)
- [x] Graceful shutdown (`cmd/flowguard/serve.go`)
- [x] Context propagation and request timeouts (`internal/web`, `internal/observability`)
- [x] Database connection pooling and limits (`pgxpool`, validated config)
- [ ] Job retry and failure-state policy (documented; River implementation pending M2)
- [ ] OpenTelemetry integration where useful (planned M4; Prometheus text metrics exist in M1)
- [x] Dockerfile with multi-stage build (`deploy/Dockerfile`)
- [x] Docker Compose development environment (`deploy/docker-compose.yml`, `Makefile`)
- [x] Reproducible local setup (`make env`, `make up`, `make check`)
- [x] Architecture Decision Records for consequential decisions (`docs/decisions/0001–0010`)

### 3. n8n integration

- [x] Identify supported n8n versions (verified against `n8nio/n8n:3.4.3`; compatibility matrix still to publish)
- [x] Connect to an n8n instance using supported authentication (client sends `X-N8N-API-KEY`; spike verified against real n8n)
- [x] Store credentials securely (AES-256-GCM, AAD-bound to instance ID, unit + PostgreSQL tests)
- [ ] Test connection and display connection status (service implemented; UI pending)
- [x] Discover workflows through the supported public API (client + sync service, paginated)
- [x] Retrieve workflow metadata (name, active, version IDs, trigger count, timestamps)
- [x] Retrieve execution metadata (status, mode, timestamps, retry links, workflow version)
- [x] Handle pagination (opaque cursors; page cap fails loudly)
- [x] Handle API rate limits (Retry-After honoured up to a cap; 429 is retried)
- [x] Handle authentication failures (classified `auth_failed`)
- [x] Handle unavailable n8n instances (classified `unreachable`)
- [x] Handle API version incompatibilities (404/400 classified `incompatible`)
- [x] Track workflow identity and version/change information where supported (`activeVersionId`, `versionId`)
- [x] Identify available execution lifecycle events and webhook options (public API has no push subscription; poll executions)
- [x] Define polling versus event-driven ingestion (polling-first by decision; see `docs/research.md`)
- [x] Avoid relying on private editor APIs (ADR-0005; product/design constraint)
- [x] Avoid direct access to n8n's internal database (ADR-0005; product/design constraint)
- [ ] Document required n8n permissions (scopes observed in spike; docs pending)
- [ ] Document Docker networking requirements
- [x] Test against a real local n8n instance (read-only spike on n8n 3.4.3; write-side endpoints untested)

### 4. Core domain model

- [x] Define workflow (`docs/domain-model.md`, `docs/architecture/data-model.md`)
- [x] Define workflow version or revision reference (`docs/architecture/data-model.md`)
- [x] Define workflow contract (`docs/product.md` §5, `docs/domain-model.md` §5)
- [x] Define contract test (`docs/domain-model.md`)
- [x] Define test fixture (`docs/domain-model.md`)
- [x] Define business operation (`docs/domain-model.md`)
- [x] Define execution (`docs/domain-model.md`)
- [x] Define checkpoint (`docs/domain-model.md`)
- [x] Define assertion (`docs/domain-model.md`)
- [x] Define evidence record (`docs/architecture/data-model.md`)
- [x] Define incident (`docs/domain-model.md`)
- [x] Define recovery plan (`docs/domain-model.md`, `docs/guides/recovery.md`)
- [x] Define recovery attempt (`docs/domain-model.md`, `docs/guides/recovery.md`)
- [x] Define integration/dependency (`docs/domain-model.md`)
- [x] Define cost record (`docs/domain-model.md`)
- [x] Define audit event (`docs/architecture/data-model.md`, implemented `audit_events`)
- [x] Define relationships and lifecycle transitions (`docs/domain-model.md` state machine)
- [x] Define data retention rules (`docs/architecture/data-model.md` §4)
- [ ] Define tenant and ownership boundaries, even if single-user initially

**Business operation states**

- [x] Received (documented; implementation pending M3/M4)
- [x] Validating (documented; implementation pending M3/M4)
- [x] Rejected (documented; implementation pending M3/M4)
- [x] Processing (documented; implementation pending M3/M4)
- [x] Verifying (documented; implementation pending M3/M4)
- [x] Verified (documented; implementation pending M3/M4)
- [x] Unknown (documented; implementation pending M3/M4)
- [x] Failed (documented; implementation pending M3/M4)
- [x] Partially completed (documented; implementation pending M3/M4)

`Unknown` must remain distinct from `Failed`. A destination may have committed an
action even if the response was lost.

### 5. Workflow Contracts and Test Lab

- [ ] Create a workflow contract
- [ ] Define expected input schema
- [ ] Define expected output schema
- [ ] Define preconditions
- [ ] Define postconditions
- [ ] Define business invariants
- [ ] Define dependency expectations
- [ ] Define expected completion time or SLO
- [ ] Define replay-safety classification
- [ ] Define required evidence
- [ ] Create reusable test fixtures
- [x] Validate input and output JSON schemas (`internal/evaluator` JSON Schema evaluator + tests)
- [x] Implement deterministic assertions in Go (`schema`, `exact`, `regex`, `business_rule`)
- [x] Support business-level assertions (`internal/evaluator` business-rule conditions)
- [ ] Run contract tests against representative data
- [ ] Store test results and evidence
- [ ] Detect regression against previous passing tests
- [ ] Show failures with actionable explanations
- [ ] Document contract authoring and maintenance

### 6. Reliability monitoring

- [ ] Detect failed executions
- [ ] Detect stale or unusually long-running executions
- [ ] Detect repeated failures
- [ ] Detect retry amplification
- [ ] Detect recurring dependency errors
- [ ] Detect API 429 and 5xx patterns where observable
- [ ] Detect missing or incomplete error handling where observable
- [ ] Track execution duration
- [ ] Track business-operation duration
- [ ] Track failure frequency
- [ ] Track partial completion
- [ ] Track unknown outcomes
- [ ] Detect silent business-output failures through contract verification
- [ ] Avoid treating every execution failure as a business failure
- [ ] Avoid treating every successful execution as a verified business outcome
- [ ] Provide useful incident context
- [ ] Prevent duplicate incident creation for the same underlying problem
- [ ] Test monitoring against simulated failure scenarios

### 7. Recovery Assistant

- [ ] Classify recovery safety
- [ ] Classify actions as safe, conditional, unsafe, or unknown
- [ ] Identify completed checkpoints
- [ ] Identify incomplete checkpoints
- [ ] Determine whether a destination action may already have succeeded
- [ ] Verify destination state before replay where possible
- [ ] Define recovery preconditions
- [ ] Define authorization requirements
- [ ] Define human approval requirements
- [ ] Record recovery attempts
- [ ] Record recovery outcomes
- [ ] Verify postconditions after recovery
- [ ] Prevent uncontrolled retry loops
- [ ] Prevent duplicate side effects
- [ ] Provide a clear manual recovery path
- [ ] Audit every recovery action

**Recovery classes**

- [ ] Class 1: automatic and safe
- [ ] Class 2: conditional, guarded, and verified
- [ ] Class 3: human approval required

- [x] Do not promise exactly-once execution (documented in `docs/guides/recovery.md`)
- [x] Do not automatically retry high-impact side effects without safeguards (documented)
- [x] Do not let an LLM independently modify workflows or execute recovery actions (documented)

### 8. Maintenance and economics

- [ ] Track execution volume
- [ ] Track verified business outcomes
- [ ] Track failed business operations
- [ ] Track partial completions
- [ ] Track recovery attempts
- [ ] Track rework where measurable
- [ ] Track cost per execution where data is available
- [ ] Track cost per verified outcome where data is available
- [ ] Distinguish measured values from estimates
- [ ] Generate a prioritized maintenance backlog
- [ ] Show severity and business impact
- [ ] Include evidence for each recommendation
- [ ] Include suggested remediation
- [ ] Include estimated effort where defensible
- [ ] Generate a periodic reliability report
- [ ] Make reports exportable

### 9. Security and privacy

- [x] Define threat model (`docs/architecture/threat-model.md`)
- [x] Define authentication and authorization (`docs/architecture/security.md`, implemented)
- [x] Protect n8n API credentials (AES-256-GCM at rest, never logged or rendered)
- [x] Encrypt sensitive credentials at rest (key from `FLOWGUARD_ENCRYPTION_KEY`; AAD-bound)
- [x] Avoid logging secrets (implemented auth logging; n8n client errors contain no key)
- [ ] Redact sensitive payload fields (M2 evidence pipeline pending; FlowGuard only fetches metadata)
- [x] Minimize stored execution data (metadata-first policy in ADR-0008; only metadata columns stored)
- [ ] Define data retention and deletion (documented in `docs/architecture/data-model.md`; enforcement jobs pending)
- [x] Validate all incoming data (form validation, config validation; expand with M2 JSON schemas)
- [x] Protect against SSRF (resolve-then-dial guard rejects metadata/link-local/multicast; allows self-hosted private/loopback)
- [x] Protect against SQL injection (parameterized pgx/sqlc)
- [x] Protect against CSRF (signed double-submit tokens, tests)
- [x] Protect against XSS (templ contextual escaping, CSP)
- [x] Apply request size limits (`FLOWGUARD_MAX_BODY_BYTES`)
- [x] Apply timeouts and resource limits (HTTP timeouts, pool limits, body limits)
- [x] Audit sensitive operations (append-only audit trail, trigger-protected)
- [ ] Restrict recovery permissions (M4 pending)
- [x] Document backup security (`docs/guides/recovery.md`, `docs/operations/runbook.md`)
- [x] Document deployment security (`docs/operations/runbook.md`, `docs/architecture/security.md`)
- [ ] Review dependencies for vulnerabilities (`govulncheck` target exists; run + record evidence)

### 9a. Failure readiness and resilience

_Design principle: FlowGuard must stay safe, observable, recoverable and predictable when its own components fail. Full checklist and evidence: [`docs/architecture/reliability.md`](docs/architecture/reliability.md); per-component analysis: [`docs/architecture/fmea.md`](docs/architecture/fmea.md). These are targets until tests prove them._

**P0 — required from the beginning**

- [x] Idempotency keys and unique constraints for ingested n8n resources
- [x] Database transactions for related state changes (business row + audit)
- [x] Durable event ingestion into PostgreSQL before acknowledgement
- [x] Bounded retries (hard cap 3) in the n8n client
- [ ] Exponential backoff with jitter (backoff exists; jitter pending)
- [ ] Explicit business-operation state machine (M3)
- [x] Structured append-only audit history
- [x] Graceful shutdown with a drain deadline
- [ ] Failure injection tests beyond httptest error paths (kill app, restart DB, disconnect n8n)

**P1/P2**

- [x] Circuit breaker for a persistently failing n8n dependency
- [ ] Backpressure, reconciliation jobs, dead-letter handling
- [ ] Worker/queue visibility (queue depth, oldest pending job, failed jobs)
- [ ] Retention and cleanup for stored executions
- [ ] Backup/restore drill with documented RPO/RTO
- [ ] Restart recovery proofs (app, PostgreSQL, workers)
- [ ] HA PostgreSQL, distributed workers, disaster-recovery automation (scale-driven)

**Guarantees to prove before release**

- [x] No false success acknowledgement on database failure (redirect only after commit)
- [x] n8n outage degrades the integration without corrupting local state
- [ ] Acknowledged events durably recorded (webhook ingestion not built yet)
- [ ] Duplicate-safe processing (business-operation level)
- [ ] Job recovery after process restart (River pending)
- [ ] No blind replay of uncertain external side effects (Recovery Assistant pending)
- [ ] Recovery pre/postcondition verification

### 10. Testing and quality assurance

- [ ] Unit tests for domain logic (domain state machines not yet implemented)
- [x] Unit tests for contract assertions (`internal/evaluator`)
- [ ] Unit tests for state transitions (pending state machine)
- [ ] Unit tests for replay-safety classification (pending)
- [x] Repository/database integration tests (`internal/storage/store_integration_test.go`)
- [x] API handler tests using `httptest` (`internal/web/web_test.go`)
- [x] Background job tests (`internal/jobs`: worker unit tests + River start/insert/work/stop integration test; kill-restart test pending)
- [x] n8n integration tests (`internal/n8n` httptest suites + real read-only spike; live end-to-end run pending)
- [x] Migration tests (`store_integration_test.go`)
- [x] Authentication tests (`internal/auth`, `internal/web`)
- [x] Authorization tests (`internal/web`, role matrix)
- [ ] Failure-path tests (partial coverage; expand with M2)
- [ ] Retry and timeout tests (M2 pending)
- [ ] Duplicate event tests (M2 pending)
- [ ] Partial-completion tests (M3/M4 pending)
- [ ] Unknown-outcome tests (M3/M4 pending)
- [ ] Regression tests (M3 pending)
- [ ] Load and resource tests (later milestone; benchmark targets documented)
- [ ] Backup and restore tests (M6 drill pending)
- [ ] End-to-end smoke tests (Playwright suite pending)
- [ ] CI pipeline runs all required tests (workflow exists; remote run not yet verified)
- [ ] Define minimum release quality gates (draft in `docs/test-strategy.md`; release gate checklist pending)

### 11. Demo and integration fixtures

- [ ] Build healthy workflow fixture (A: healthy pass)
- [ ] Build simulated API failure fixture (B: failure + recovery)
- [ ] Build retry and error-handler fixture (B)
- [ ] Build silent business-failure fixture (C: HTTP 200 wrong business result)
- [ ] Build duplicate-event fixture
- [ ] Build partial-completion fixture
- [ ] Build regression fixture
- [ ] Ensure fixtures do not trigger real external side effects
- [ ] Use fixtures in automated tests
- [ ] Use fixtures in documentation
- [ ] Use fixtures in demo recordings
- [ ] Keep fixtures version-controlled

### 12. User interface

- [ ] Connection setup screen
- [ ] Connection health screen
- [ ] Workflow inventory
- [ ] Workflow detail screen
- [ ] Contract editor
- [ ] Test runner
- [ ] Test result view
- [x] Reliability overview shell (`/` dashboard, status partial)
- [ ] Business operations view
- [ ] Incident detail view
- [ ] Recovery review and approval view
- [ ] Maintenance backlog
- [ ] Cost and outcome reporting
- [x] Audit history (recent audit table on overview; dedicated view pending)
- [ ] Empty states (partial — dashboard/users have some)
- [ ] Loading states
- [ ] Error states
- [ ] Responsive layout
- [x] Accessible forms and controls (labels on auth/users; formal a11y audit pending)
- [ ] Clear distinction between execution status and business outcome

### 13. Documentation and visual assets

- [ ] README with clear positioning (initial README exists; rewrite to requested sections pending)
- [x] Problem statement (`README.md`, `docs/product.md`)
- [ ] Feature overview (partial)
- [ ] Architecture diagram (Mermaid exists in `docs/architecture/overview.md`; requested asset/section pending)
- [ ] Data model diagram
- [ ] Event lifecycle diagram
- [ ] Recovery lifecycle diagram
- [ ] Security model (`docs/architecture/security.md` exists; docs tree migration pending)
- [ ] Installation guide (`docs/operations/runbook.md` quick start exists; dedicated guide pending)
- [ ] Configuration guide
- [ ] Docker Compose guide
- [ ] First n8n connection guide
- [ ] First workflow contract guide
- [ ] Regression testing guide
- [ ] Incident diagnosis guide
- [ ] Recovery guide
- [ ] Backup and restore guide
- [ ] Troubleshooting guide
- [ ] API documentation
- [ ] Compatibility matrix
- [ ] FAQ
- [ ] Roadmap (exists; update to Go-only direction pending)
- [ ] Contributing guide
- [x] License and third-party notices (`LICENSE` Apache-2.0; third-party notices pending)
- [ ] Real application screenshots
- [ ] Short demo recording
- [ ] Captions or transcript for the demo
- [ ] Screenshots match the released product
- [ ] No generated mockup presented as a real product screenshot

### 14. Deployment and operations

- [x] Production Docker image (`deploy/Dockerfile`, distroless non-root)
- [ ] Versioned releases
- [x] Database migration on deployment (embedded goose + auto-migrate)
- [x] Health checks (`/healthz`, container healthcheck)
- [x] Readiness checks (`/readyz`)
- [x] Graceful shutdown (`FLOWGUARD_SHUTDOWN_TIMEOUT`)
- [x] Persistent database storage (Compose named volume)
- [ ] Backup procedure (documented in `docs/guides/recovery.md`; script pending)
- [ ] Restore procedure (documented in `docs/guides/recovery.md`; drill pending)
- [ ] Log collection guidance
- [ ] Metrics guidance (endpoint exists; ops guide pending)
- [ ] Resource requirements
- [x] Upgrade procedure (documented in `docs/operations/runbook.md`)
- [ ] Rollback procedure (documented in `docs/operations/runbook.md`; drill pending)
- [ ] Failure recovery procedure (documented in `docs/guides/recovery.md`; test/drill pending)
- [x] Configuration reference (`docs/operations/runbook.md` §2)
- [x] Deployment examples (`deploy/docker-compose.yml`, `.env.example`)
- [x] Verify clean installation from scratch (`make env && make up` + smoke test)

### 15. Open-source release and community

- [x] Choose license after reviewing dependencies and product goals (Apache-2.0)
- [x] Add LICENSE
- [ ] Add CONTRIBUTING.md
- [ ] Add CODE_OF_CONDUCT.md
- [ ] Add SECURITY.md
- [ ] Add issue templates
- [ ] Add pull request template
- [x] Add GitHub Actions CI (workflow exists; remote verification pending)
- [ ] Add release workflow
- [ ] Add changelog
- [ ] Add versioning policy
- [ ] Define support policy
- [ ] Define contribution process
- [x] Publish roadmap (`docs/roadmap.md`; update pending)
- [ ] Create reproducible demo
- [ ] Test installation by someone other than the author

### 16. Agency and commercial validation

- [x] Define the first target customer segment (`docs/product.md` §3)
- [ ] Identify real n8n users and agencies to interview
- [ ] Validate the cost of workflow failures
- [ ] Validate willingness to pay for reliability and maintenance
- [ ] Identify the most expensive recurring failure types
- [ ] Create a before/after reliability case study
- [ ] Define an implementation service
- [ ] Define a workflow reliability audit
- [ ] Define ongoing maintenance and monitoring
- [ ] Define custom integration services
- [ ] Define measurable service outcomes
- [ ] Create a demo-led landing page
- [ ] Create a clear OSS-to-services path
- [ ] Avoid making commercial claims without evidence

### 17. Release gates

| Gate | Required evidence | Status |
| --- | --- | --- |
| Functional | Core user journeys work | Pending M2/M3 journeys |
| Correctness | Domain and contract tests pass | Evaluator tests pass; domain/job tests pending |
| Integration | Tested against supported n8n version | Spike in progress (n8n 3.4.3) |
| Reliability | Failure, retry, duplicate, partial-completion scenarios pass | Pending |
| Security | Threat model and security checks completed | Auth/CSRF tests pass; M2/M4 security pending |
| Operations | Fresh install, backup, restore verified | Fresh install verified; backup/restore pending |
| Documentation | Another person can install and use it | Pending docs tree + clean-machine test |
| Demo | Demo reproduces documented behaviour | Pending |
| Release | Version, changelog, artifacts published | Pending |

### 18. Priority order

**P0 — Prove the core product (next)**

- n8n connection and workflow discovery
- Business operation model
- Workflow Contracts
- Deterministic contract tests
- Duplicate side-effect detection/safety classification
- Partial-completion tracking
- Silent business-failure detection
- Three reproducible demo workflows

**P1 — Make it operationally useful**

- Reliability monitoring; incident diagnosis; safe recovery recommendations;
  human-approved recovery; maintenance backlog; basic outcome reporting

**P2 — Production maturity**

- Security hardening; backup/restore; observability; compatibility matrix;
  deployment documentation; CI/release automation

**P3 — Expansion**

- Advanced cost analytics; more integrations; advanced document-integrity;
  optional AI-assisted diagnosis; additional recovery automation

### 19. Definition of done — apply to every feature

- [ ] Requirement is documented
- [ ] Acceptance criteria are explicit
- [ ] Domain behaviour is defined
- [ ] Implementation is complete
- [ ] Error paths are handled
- [ ] Tests are written and passing
- [ ] Security implications are reviewed
- [ ] Logs and evidence are available
- [ ] UI states are handled
- [ ] Documentation is updated
- [ ] Demo or reproduction path exists
- [ ] No known critical regression remains

## Progress tracker

**Major areas complete: 0 of 16** (no area yet satisfies every checklist item).
Partial progress is concentrated in Architecture/Technical Foundation, Security,
Testing, Deployment, and initial documentation. This is an evidence-based
tracker, not a claim of readiness.

| Area | Status | Next evidence needed |
| --- | --- | --- |
| Product definition | Partial | n8n API compatibility/licensing spike; risk register |
| Architecture | Partial | River jobs, OTel, CI drift checks, docs aligned |
| n8n integration | Not started | Spike report → public API client + encrypted credentials |
| Domain model | Definitions only | PostgreSQL schema + state machine + tests |
| Contracts and Test Lab | Evaluator only | Contract CRUD, fixtures, orchestration, reports |
| Reliability monitoring | Not started | Execution evidence pipeline + detectors |
| Recovery Assistant | Engine only | M6 classification/planner/execution/reconciliation engine; Recovery Center UI and approval views (M7) |
| Maintenance and economics | Not started | Cost/outcome reporting + backlog |
| Security | Partial | API key encryption, SSRF guards, redaction, recovery permissions |
| Testing | Partial | Rerun integration after templ; M2 fault/durability tests; CI run |
| Demo fixtures | Not started | Workflows A/B/C in real n8n + no-side-effect checks |
| User interface | Shell only | Connection, Test Lab, detection, diagnosis, recovery screens |
| Documentation and visuals | Partial | Requested docs tree, diagrams, screenshots, recorded demo |
| Deployment and operations | Partial | Backup/restore drill, release versioning, ops guides |
| Open-source release | Partial | Community files, release workflow, changelog |
| Commercial validation | Not started | Interviews + evidence-based case study |

## Parallel workstreams (disjoint file ownership)

| Stream | Owner | Files | Status |
| --- | --- | --- | --- |
| n8n API spike | debugger subagent | `/tmp/opencode/m2_n8n_spike.md` only | ✅ DONE — report written, key never printed |
| Docs + diagrams | delegated docs writer → **main agent** | `README.md`, `docs/**` | ✅ RESTRUCTURED 2026-12-20 (`docs/{getting-started,guides,architecture,operations,diagrams,screenshots,decisions}` + root product/research/domain/roadmap/test-strategy); remaining: demo recording and future M3/M4 screenshots |
| OpenSpec alignment | delegated spec engineer → **main agent** | `openspec/**` | ✅ DONE 2026-12-20 — Go-only stack, templ drift checked, River recorded, new `add-go-evaluator` change validates strictly |
| Core code + M2 | main agent | `cmd/**`, `internal/**`, `migrations/**`, `web/**`, `deploy/**`, `.github/**`, `Makefile`, `go.mod` | 🔄 IN PROGRESS — n8n client/secret/storage/service done; web UI + River + live run pending |
| Visual proof | later delegated UI/test agent | `scripts/capture*`, `docs/screenshots/**`, `docs/demo/**` | ⏳ TODO |

## M2 remaining (next iterations, in order)

1. Web UI for n8n instances: list, register form, connection test, sync now, detail page (workflow inventory + executions), empty/loading/error states, role-gated actions; wire `n8n.Service` into `web.Deps` and `cmd/flowguard/serve.go`. *(Done: pages + routes + wiring; live smoke passed. Remaining: HTMX partials/loading states and a11y pass.)*
2. Live read-only run against the running n8n 3.4.3 instance using the scoped key in `/tmp/opencode/n8n_api_key` (never print it); verify stored workflows/executions match the spike counts. *(Done 2026-12-20: connection `connected`, 6 workflows stored, execution 179 ingested and shown in the UI. The flowbench n8n had `EXECUTIONS_DATA_SAVE_ON_SUCCESS=none`, so a temporary runtime compose override enabled execution saving for the test and was reverted afterwards; no flowbench files were edited.)*
3. River background polling jobs (durable enqueue, bounded retries) replacing any ad-hoc ticker. *(Done in `internal/jobs`; wire into serve.go already done. Remaining: expose queue depth/failed-job metrics.)*
4. Three permanent fixture workflows A/B/C in n8n (healthy pass, failure + recovery, silent business failure) and their contracts.
5. Docs: requested tree restructured; remaining = demo recording with captions, Test Lab/debugging/recovery screenshots (blocked on M3/M4), and keeping README updated. OpenSpec alignment done.
6. CI templ drift check added to `.github/workflows/ci.yml` (golangci-lint pinned to v2.16.0); verify the first remote CI run after pushing.
7. Failure readiness follow-ups from `docs/architecture/fmea.md`: API-key rotation path, 429 status classification, shared circuit-breaker state across requests, retention/cleanup, failure-injection tests T01–T22.

## Milestone M6 — Recovery & Reconciliation Engine

_Started 2026-12-21. Task source of truth for M6. No external tracker._

**Principle:** self-healing restores a *verified business outcome*, not a green
execution. The planner is deterministic and read-only; the executor performs
only registered, authorized actions. No AI/LLM on the recovery path.

### M6.1 — Recovery safety classification

- [x] `internal/domain/recovery.go`: `RecoverySafety`, `RecoveryAction`,
      `RecoveryPlanStatus`, `RecoveryAttemptStatus`, `ReconciliationOutcome`,
      `RecoveryPlan`, `RecoveryAttempt`, `ReconciliationResult`.
- [x] `internal/recovery/classifier.go`: deterministic, fail-closed classifier
      over operation state + checkpoint status/replay-safety + contract validity.
- [x] Table-driven tests for every row of the M6 classification matrix.

### M6.2 — Checkpoint-aware planner

- [x] `internal/recovery/planner.go`: pure deterministic planner producing
      action + reason + evidence refs + policy version + expiry.
- [x] Decisions: resume, retry idempotent, reconcile, wait, require approval,
      manual intervention, reject.
- [x] Dry-run planning (no persistence) and persisted plans; plan content is
      immutable after creation (hash pinned).
- [x] Expired plans cannot execute.

### M6.3 — Durable recovery history

- [x] `migrations/0006_recovery_attempts.sql`: `recovery_plans`,
      `recovery_attempts`, `reconciliation_attempts` (append-only history,
      partial unique indexes, lease columns, bounded JSON evidence).
- [x] sqlc queries + `internal/storage/store_recovery.go` with explicit
      transactions and audit rows.
- [x] Optimistic locking on plans; one active plan per operation; one active
      attempt per operation; idempotent `request_key`.

### M6.4 — Bounded reconciliation

- [x] `internal/reconciliation/`: `Strategy` interface, registry, read-only
      service, bounded scan, backoff, per-operation lease.
- [x] Outcomes: `verified`, `mismatch`, `inconclusive`, `unavailable`.
- [x] Inconclusive/unavailable never become success or failure.
- [x] River periodic scan job, bounded batch, no overlapping work.

### M6.5 — Recovery execution safeguards

- [x] `internal/recovery/service.go`: approve, execute, dry-run, list.
- [x] Preconditions: plan approved + unexpired, operation version unchanged,
      safety revalidated, retry budget, attempt lease.
- [x] Action registry: replay actions fail closed when no executor is
      registered; reconciliation action delegates read-only.
- [x] Postconditions verified before reporting success; original history never
      overwritten.

### M6.6 — Tests

- [x] Unit: classification matrix, planner determinism, expiry, budget,
      registry fail-closed.
- [x] PostgreSQL integration: concurrent plans, duplicate attempts, lease
      reclaim, optimistic conflict, reconciliation dedupe, append-only history.
- [x] Crash/fault injection: crash before/after execution, ambiguous outcome,
      failed postcondition, retry exhaustion.

### M6 acceptance gates

| Gate | Requirement |
| --- | --- |
| Classification | Deterministic and fail-closed |
| Planning | Checkpoint-aware, immutable, expiring |
| Persistence | Durable, append-only, auditable |
| Concurrency | No duplicate recovery/reconciliation ownership |
| Reconciliation | Read-only by default, bounded |
| Safety | Unknown never becomes assumed success/failure |
| Verification | Postconditions checked before success |

**Verification evidence (2026-12-21):** `make fmt`, `make vet`, `make lint`
(0 issues), `go test ./...`, and `make test-integration` (PostgreSQL 17:
`internal/storage`, `internal/web`, `internal/jobs`, `internal/recovery`,
`internal/reconciliation`, `-race -count=1`) all passed.

### M6 out of scope (explicitly later milestones)

Recovery Center UI, circuit breakers/dependency health, worker heartbeat and
fencing beyond recovery leases, compensation, drift detection, release work.

## Milestone M7 — Recovery Center UI

_Scope defined and approved 2026-12-21. OpenSpec proposal:
`openspec/changes/add-recovery-center-m7`. **Implemented and verified
2026-12-21**; preserve all M6 invariants — do not weaken classification,
planning, persistence, lease, budget, postcondition, or reconciliation
semantics for UI convenience._

### M7.1 — Web service wiring and bounded read model

- [x] Add narrow `RecoveryService`, `ReconciliationService`, and operation query
      interfaces to `internal/web`.
- [x] Wire existing recovery/reconciliation/operation services into `web.Deps`
      from `cmd/flowguard/serve.go` without constructing duplicate service
      instances.
- [x] Implement the `/recovery` queue with bounded size, deterministic order,
      state filter, and no N+1 reconstruction; add a bounded read-only sqlc
      query if needed (no schema migration unless justified).
- [x] Show explicit empty, loading, and error states.

### M7.2 — Operation recovery detail and actions

- [x] Add `/recovery/{operationID}` detail showing operation identity,
      state/version, checkpoints, safety/action/reason, immutable plans,
      recovery attempts, reconciliation history, and transitions.
- [x] Add CSRF-protected action endpoints:
  - dry-run classification (no persistence; authenticated users);
  - create plan (owner/admin);
  - approve plan with expected version (owner/admin);
  - execute approved plan with request key/idempotency key (owner/admin);
  - trigger read-only reconciliation (owner/admin).
- [x] Verify plan belongs to the route operation; derive actor metadata from the
      authenticated session for every audit event.
- [x] Map M6 errors to safe, actionable messages (stale version, expired plan,
      policy mismatch, conflict/lease in progress, backoff/budget/deadline,
      conditional key required, action not registered) without internal details.
- [x] Preserve fail-closed behaviour: unregistered replay actions are never
      reported as successful; reconciliation remains read-only.
- [x] Bound and escape displayed evidence/history; never render secrets or
      raw internal errors.
- [x] Make verification scope and external ambiguity explicit in the UI: show
      deterministic next-step guidance, state that local classification and
      `checkpoint-evidence/v1` do not query external providers, and list
      unimplemented capabilities (external state verification, cross-system
      consistency, drift, compensation).

### M7.3 — Templates and navigation

- [x] Add Recovery Center queue and detail templ pages using existing typed
      props/render helpers.
- [x] Add accessible forms with labels, disabled/explanatory states where
      appropriate, and no dead controls.
- [x] Add Recovery navigation entry and dashboard entry point.
- [x] Regenerate templ and commit `*_templ.go`.

### M7.4 — Tests and documentation

- [x] Handler unit tests: role matrix, anonymous redirects/HTMX 401, CSRF,
      invalid/unknown IDs, wrong-operation plan, stale/expired/in-progress
      errors, conditional idempotency key, actor propagation, internal-error
      hiding.
- [x] Renderer tests: populated/empty/error states, escaping, bounded evidence.
- [x] PostgreSQL integration: plan → approve → reconcile/guarded execution via
      web; persisted history and audit rows; viewer/member denial leaves state
      unchanged; replay fail-closed; stale version no mutation.
- [x] Update `docs/guides/recovery.md` with UI workflow, permissions, and limits.

### M7 acceptance gates

| Gate | Requirement |
| --- | --- |
| Authorization | View all authenticated; mutations server-side owner/admin only |
| CSRF | Every mutation requires valid CSRF token |
| Engine reuse | Web uses M6 services only; no direct recovery-table writes |
| Fail closed | Replay without executor and unknown outcomes never shown as success |
| Bounded UI | Bounded queue/history/evidence rendering; no N+1 reads |
| Concurrency | Stale versions/leases/conflicts surfaced safely without extra mutation |
| Audit | Session metadata (user ID, IP, request ID) recorded in M6 audit events |
| Tests | Unit, renderer, and PostgreSQL integration tests pass |
| Documentation | Recovery guide and plan updated with executed evidence |

**Verification evidence (2026-12-21):** `make fmt`, `make vet`, `make lint`
(0 issues), `go test -race -count=1 ./...` (all packages pass), and
`make test-integration` (PostgreSQL 17 disposable container; `internal/storage`,
`internal/web`, `internal/jobs`, `internal/recovery`,
`internal/reconciliation` all pass) executed after the M7 implementation and
transparency changes. Added handler unit tests, renderer tests, and PostgreSQL
integration tests covering authorization/role denial, CSRF, stale/expired/
in-progress/backoff/budget/conditional-key/action-not-registered errors,
fail-closed replay with unchanged state/audit, actor attribution, bounded/redacted
evidence, and verification-scope/guidance presentation.

### M7 out of scope (explicitly later milestones)

Registering replay executors or enabling automatic side effects, circuit
breakers/dependency health, worker heartbeat/fencing, compensation, drift
detection, release management, alerting email/webhooks, a JSON API,
multi-tenant authorization, and SSO/OIDC.
