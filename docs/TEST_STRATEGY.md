# FlowGuard — Test Strategy

We test failure conditions, not only happy paths. A monitoring product that
cannot prove its own durability is not trustworthy.

## 1. Test layers

| Layer | Tooling | Network | Runtime | Gate |
| --- | --- | --- | --- | --- |
| Unit | `go test`, fakes, `httptest` | none | < 60 s | every push |
| Integration | real PostgreSQL (disposable container) | localhost only | < 5 min | every push |
| Contract | n8n public API fixtures (M2) | none (fixtures) | < 30 s | every push |
| Fault injection | integration harness | localhost only | < 10 min | nightly + release |
| Security | authorization/CSRF/SSRF tests | localhost only | < 2 min | every push |
| UI | Playwright (M3+) | localhost | < 5 min | PRs touching UI |
| Evals | Optional LLM-judge harness (M5) | mocked unless manual | separate pipeline | nightly |

**No real third-party API calls in unit or integration tests.** n8n responses are
recorded fixtures; the live n8n spike is a separate, manually-run experiment.

## 2. Required scenarios

| Category | Scenarios |
| --- | --- |
| Unit | Config validation, password hashing/verification, session token hashing, CSRF sign/verify/tamper, rate limiter, role authorization matrix, retry classification |
| Integration | Migrations from empty DB, migration idempotency, unique constraints, session lifecycle, audit transactionality, pool reconnection |
| Contract | Supported n8n versions/API schemas, pagination, error codes |
| Fault injection | Network outage, DB disconnect, 429 with `Retry-After`, 5xx, malformed payload, duplicate delivery |
| Concurrency | Duplicate events simultaneously, concurrent session updates, parallel ingestion |
| Recovery | Restart during processing, interrupted jobs, crash-after-persist |
| Security | Auth bypass attempts, CSRF missing/wrong/cross-session, SSRF to metadata/loopback (M2), session fixation |
| Resource | Oversized payloads, bounded concurrency, body limits |
| UI | HTMX partials, CSRF on forms, accessible labels, session expiry handling |

## 3. Durability proof (the canonical test)

> Kill the FlowGuard process after an event is persisted but before processing
> completes. Restart it. Verify the event is eventually processed exactly once at
> the business-state level.

Implemented in M2 as an integration test:

1. Insert an event through the ingestion handler (or direct store call) and
   commit.
2. Simulate crash: abandon the process/transaction context without processing.
3. Start a new worker/processor against the same database.
4. Assert: one inbox row, one processed marker, one business-state transition,
   zero duplicates after redelivery of the same event.

## 4. Migration tests

- Apply all migrations to an empty database.
- Re-run migrations (idempotent no-op).
- Assert the expected tables/constraints exist (query `information_schema`).
- Assert unique constraints reject duplicates.
- Assert append-only grants for `audit_events` (application role cannot
  `UPDATE`/`DELETE`).

## 5. Running gates locally

```bash
make check          # fmt → vet → lint → unit → integration
make test           # unit only
make test-integration   # starts a disposable postgres, runs integration tests
make test-race      # unit + integration with -race
make vuln           # govulncheck
```

CI mirrors these gates in separate jobs (`lint`, `unit`, `integration`) so a red
lint never burns a database runner.

## 6. CI gates (GitHub Actions)

| Job | Command |
| --- | --- |
| `lint` | `gofmt -l`, `go vet`, `golangci-lint run` |
| `build` | `go build ./...`, Docker image build |
| `unit` | `go test -race ./...` (no DB) |
| `integration` | PostgreSQL service + `go test -tags=integration ./...` |
| `vuln` | `govulncheck ./...` |
| `security` | authorization/CSRF tests (part of unit/integration) |

`integration` depends on `lint`, `unit` and `build`.

## 7. Definition of done per task

- Tests written first (or alongside) and failing before the fix/feature.
- Unit + integration green locally before push.
- Race detector clean.
- No real API calls; no sleeps used as synchronization.
- Documentation updated when behaviour or config changes.
- Audit/authorization implications reviewed for every new endpoint.

## 8. Manual experiment (n8n spike, M2)

Connect to a real n8n instance and record: fields returned by
`GET /api/v1/executions`, pagination behaviour, status values, rate-limit
headers, error codes, whether workflow version identity is exposed. Handle a
simulated outage and reconcile missed executions after restart. Findings update
`docs/RESEARCH.md` and the M2 design before implementation continues.
