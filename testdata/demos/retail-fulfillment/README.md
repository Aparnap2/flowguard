# Retail Fulfillment Reference Demo

Models an interconnected retail fulfillment pipeline in FlowGuard without
replacing n8n as the workflow orchestrator:

`order.intake → order.verify → courier.book → packing_evidence.upload → customer.notify → accounting.reconcile`

## Failure modes demonstrated

Run the deterministic failure-injection test:

```bash
go test -v ./internal/failurelab/...
```

It exercises:

1. **Courier booking (`normal`)** — committed to ledger and verified `confirmed`.
2. **Packing video evidence (`timeout_after_commit`)** — provider commits `vid_55` to the durable ledger before timing out. FlowGuard records `unknown` rather than blindly retrying, then resolves via read-only lookup with **0 duplicate writes**.
3. **Accounting invoice (`conflict`)** — provider records `total: 99` instead of expected `total: 150`. M8/M9 expose `conflicting` / `inconsistent` rather than treating HTTP 200 as business success.

## Contract rules

Load [`contract.json`](contract.json) into the **Contracts & Test Lab (`/contracts`)**
UI to test representative order outputs and observe deterministic pass/fail and
regression highlighting.
