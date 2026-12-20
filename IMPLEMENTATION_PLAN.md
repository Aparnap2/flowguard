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
| n8n integration spike | IN PROGRESS — existing `flowbench` stack running: `n8nio/n8n:3.4.3`, Postgres + Redis queue mode, `http://127.0.0.1:5678`; scoped public API key created and delegated to debugger subagent |
| Local `.env` | exists, ignored, mode 0600; secrets never committed or printed |
| Git | repo initialised, remote `origin` configured, no commits yet |
| OpenSpec | `openspec validate add-foundation-m1 --strict` previously clean; update for Go-only/templ pending |

## Master Execution Checklist

### 1. Product definition and scope

- [x] Define FlowGuard's target user and first use case (`docs/PRODUCT.md` §3)
- [x] Document the problem FlowGuard solves (`docs/PRODUCT.md` §1)
- [x] Define the product boundary: reliability layer around customer-owned n8n (`docs/PRODUCT.md` §1)
- [x] Confirm what FlowGuard will not do (no workflow editor replacement) (`docs/PRODUCT.md` §9)
- [x] Define the core lifecycle: Test → Observe → Verify → Diagnose → Recover → Report (`docs/PRODUCT.md` §1)
- [x] Define the difference between an n8n execution and a business operation (`docs/DOMAIN_MODEL.md` §2)
- [x] Define the Workflow Contract concept (`docs/PRODUCT.md` §5)
- [x] Define what constitutes a verified business outcome (`docs/DOMAIN_MODEL.md` §4)
- [x] Define the MVP scope and explicit non-goals (`docs/PRODUCT.md` §9)
- [x] Identify which capabilities n8n already provides natively (`docs/PRODUCT.md` §2)
- [ ] Verify n8n API capabilities, version compatibility, and licensing assumptions (spike in progress)
- [ ] Document product risks and unresolved assumptions (partially in `docs/PRODUCT.md` §11 / `docs/RESEARCH.md`)

### 2. Architecture and technical foundation

- [x] Go-only implementation. No Python runtime or evaluator (`internal/evaluator`, Go evaluator interface)
- [x] Modular monolith; one deployable binary (`cmd/flowguard`, `internal/`)
- [x] Go HTTP server and routing (`chi/v5`, `internal/web`)
- [x] HTMX-based UI; no separate SPA (`web/templates/*.templ`, vendored HTMX 2)
- [x] PostgreSQL persistence (`migrations/0001_init.sql`)
- [x] pgx + sqlc database access (`internal/storage`, `sqlc.yaml`)
- [x] Goose database migrations (embedded, advisory lock)
- [ ] River for background jobs (planned M2; not yet implemented)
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
- [x] Architecture Decision Records for consequential decisions (`docs/ADR/0001–0010`)

### 3. n8n integration

- [ ] Identify supported n8n versions
- [ ] Connect to an n8n instance using supported authentication
- [ ] Store credentials securely
- [ ] Test connection and display connection status
- [ ] Discover workflows through the supported public API
- [ ] Retrieve workflow metadata
- [ ] Retrieve execution metadata
- [ ] Handle pagination
- [ ] Handle API rate limits
- [ ] Handle authentication failures
- [ ] Handle unavailable n8n instances
- [ ] Handle API version incompatibilities
- [ ] Track workflow identity and version/change information where supported
- [ ] Identify available execution lifecycle events and webhook options
- [ ] Define polling versus event-driven ingestion
- [x] Avoid relying on private editor APIs (ADR-0005; product/design constraint)
- [x] Avoid direct access to n8n's internal database (ADR-0005; product/design constraint)
- [ ] Document required n8n permissions
- [ ] Document Docker networking requirements
- [ ] Test against a real local n8n instance (spike running against n8n 3.4.3)

### 4. Core domain model

- [x] Define workflow (`docs/DOMAIN_MODEL.md`, `docs/DATA_MODEL.md`)
- [x] Define workflow version or revision reference (`docs/DATA_MODEL.md`)
- [x] Define workflow contract (`docs/PRODUCT.md` §5, `docs/DOMAIN_MODEL.md` §5)
- [x] Define contract test (`docs/DOMAIN_MODEL.md`)
- [x] Define test fixture (`docs/DOMAIN_MODEL.md`)
- [x] Define business operation (`docs/DOMAIN_MODEL.md`)
- [x] Define execution (`docs/DOMAIN_MODEL.md`)
- [x] Define checkpoint (`docs/DOMAIN_MODEL.md`)
- [x] Define assertion (`docs/DOMAIN_MODEL.md`)
- [x] Define evidence record (`docs/DATA_MODEL.md`)
- [x] Define incident (`docs/DOMAIN_MODEL.md`)
- [x] Define recovery plan (`docs/DOMAIN_MODEL.md`, `docs/RECOVERY.md`)
- [x] Define recovery attempt (`docs/DOMAIN_MODEL.md`, `docs/RECOVERY.md`)
- [x] Define integration/dependency (`docs/DOMAIN_MODEL.md`)
- [x] Define cost record (`docs/DOMAIN_MODEL.md`)
- [x] Define audit event (`docs/DATA_MODEL.md`, implemented `audit_events`)
- [x] Define relationships and lifecycle transitions (`docs/DOMAIN_MODEL.md` state machine)
- [x] Define data retention rules (`docs/DATA_MODEL.md` §4)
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

- [x] Do not promise exactly-once execution (documented in `docs/RECOVERY.md`)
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

- [x] Define threat model (`docs/THREAT_MODEL.md`)
- [x] Define authentication and authorization (`docs/SECURITY.md`, implemented)
- [ ] Protect n8n API credentials (M2 pending)
- [ ] Encrypt sensitive credentials at rest (config key exists; M2 encryption pending)
- [x] Avoid logging secrets (implemented auth logging; review ongoing)
- [ ] Redact sensitive payload fields (M2 evidence pipeline pending)
- [x] Minimize stored execution data (metadata-first policy in ADR-0008; pipeline pending)
- [ ] Define data retention and deletion (documented in `docs/DATA_MODEL.md`; enforcement jobs pending)
- [x] Validate all incoming data (form validation, config validation; expand with M2 JSON schemas)
- [ ] Protect against SSRF (M2 n8n client pending)
- [x] Protect against SQL injection (parameterized pgx/sqlc)
- [x] Protect against CSRF (signed double-submit tokens, tests)
- [x] Protect against XSS (templ contextual escaping, CSP)
- [x] Apply request size limits (`FLOWGUARD_MAX_BODY_BYTES`)
- [x] Apply timeouts and resource limits (HTTP timeouts, pool limits, body limits)
- [x] Audit sensitive operations (append-only audit trail, trigger-protected)
- [ ] Restrict recovery permissions (M4 pending)
- [x] Document backup security (`docs/RECOVERY.md`, `docs/OPERATIONS.md`)
- [x] Document deployment security (`docs/OPERATIONS.md`, `docs/SECURITY.md`)
- [ ] Review dependencies for vulnerabilities (`govulncheck` target exists; run + record evidence)

### 10. Testing and quality assurance

- [ ] Unit tests for domain logic (domain state machines not yet implemented)
- [x] Unit tests for contract assertions (`internal/evaluator`)
- [ ] Unit tests for state transitions (pending state machine)
- [ ] Unit tests for replay-safety classification (pending)
- [x] Repository/database integration tests (`internal/storage/store_integration_test.go`)
- [x] API handler tests using `httptest` (`internal/web/web_test.go`)
- [ ] Background job tests (M2 River pending)
- [ ] n8n integration tests (M2 pending; spike first)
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
- [ ] Define minimum release quality gates (draft in `docs/TEST_STRATEGY.md`; release gate checklist pending)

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
- [x] Problem statement (`README.md`, `docs/PRODUCT.md`)
- [ ] Feature overview (partial)
- [ ] Architecture diagram (Mermaid exists in `docs/ARCHITECTURE.md`; requested asset/section pending)
- [ ] Data model diagram
- [ ] Event lifecycle diagram
- [ ] Recovery lifecycle diagram
- [ ] Security model (`docs/SECURITY.md` exists; docs tree migration pending)
- [ ] Installation guide (`docs/OPERATIONS.md` quick start exists; dedicated guide pending)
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
- [ ] Backup procedure (documented in `docs/RECOVERY.md`; script pending)
- [ ] Restore procedure (documented in `docs/RECOVERY.md`; drill pending)
- [ ] Log collection guidance
- [ ] Metrics guidance (endpoint exists; ops guide pending)
- [ ] Resource requirements
- [x] Upgrade procedure (documented in `docs/OPERATIONS.md`)
- [ ] Rollback procedure (documented in `docs/OPERATIONS.md`; drill pending)
- [ ] Failure recovery procedure (documented in `docs/RECOVERY.md`; test/drill pending)
- [x] Configuration reference (`docs/OPERATIONS.md` §2)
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
- [x] Publish roadmap (`docs/ROADMAP.md`; update pending)
- [ ] Create reproducible demo
- [ ] Test installation by someone other than the author

### 16. Agency and commercial validation

- [x] Define the first target customer segment (`docs/PRODUCT.md` §3)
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
| Recovery Assistant | Not started | Classification, approval flow, postcondition checks |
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

| Stream | Owner | Files | Task |
| --- | --- | --- | --- |
| n8n API spike | debugger subagent (running) | `/tmp/opencode/m2_n8n_spike.md` only | Verify public API endpoints against n8n 3.4.3; report fields, pagination, statuses, errors |
| Docs + diagrams | delegated docs writer | `README.md`, `docs/getting-started/**`, `docs/guides/**`, `docs/architecture/**`, `docs/operations/**`, `docs/diagrams/**`, `docs/decisions/**` | Restructure requested docs tree, remove Python references, Templ + Go evaluator, Mermaid diagrams |
| OpenSpec alignment | delegated spec engineer | `openspec/**` | Update project/design/tasks/spec for Go-only, templ, evaluator |
| Core code + M2 | main agent (after spike) | `cmd/**`, `internal/**`, `migrations/**`, `web/**`, `deploy/**`, `.github/**`, `Makefile`, `go.mod` | Rerun gates, commit baseline, implement n8n client + River ingest |
| Visual proof | later delegated UI/test agent | `scripts/capture*`, `docs/screenshots/**`, `docs/demo/**` | Capture six assets from running app; record demo + captions |
