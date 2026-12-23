## Summary
<!-- What changed and why? -->

## Verification Checklist
- [ ] `make fmt-check` and `make vet` pass
- [ ] `golangci-lint run ./...` reports 0 issues
- [ ] `go test ./... -count=1` passes
- [ ] `./scripts/test-integration.sh` passes (if storage, migrations, jobs, or handlers changed)
- [ ] Regenerated `templ` (`*_templ.go`) and `sqlc` (`internal/storage/sqlcgen/*`) outputs are committed if sources changed
- [ ] No secrets (`.env`, API keys, tokens) are printed or committed
- [ ] Documentation / `SECURITY.md` / screenshots updated honestly if behavior changed

## Scope & Safety Notes
<!-- Does this affect unknown-vs-failed semantics, idempotency, CSRF, RBAC, or audit events? -->
