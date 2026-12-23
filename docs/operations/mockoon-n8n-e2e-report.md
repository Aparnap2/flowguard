# Live Complex n8n + Mockoon E2E Verification Report

**Date:** 2026-12-23
**Environment:** FlowGuard (`:8080`) · n8n 3.4.3 (`:5678`, queue mode + worker) · Mockoon CLI (`:3005`) · PostgreSQL 17

## Artifacts created
- Mockoon API specification: [`testdata/demos/retail-fulfillment/mockoon-retail-api.json`](../../testdata/demos/retail-fulfillment/mockoon-retail-api.json)
- 10-node branching n8n workflow: [`testdata/n8n/workflow-d-retail-fulfillment-mockoon.json`](../../testdata/n8n/workflow-d-retail-fulfillment-mockoon.json) (live ID: `MJokCOD9rmCcPJPV`)
- Screenshots:
  - [`docs/screenshots/n8n-workflow-retail-mockoon.png`](../screenshots/n8n-workflow-retail-mockoon.png)
  - [`docs/screenshots/n8n-executions-mockoon.png`](../screenshots/n8n-executions-mockoon.png)
  - [`docs/screenshots/instance-detail-mockoon.png`](../screenshots/instance-detail-mockoon.png)

## Workflow topology
`Order Webhook` → `Validate Order` (Mockoon `/api/orders/validate`) → `Order Valid?`
- **True branch:** `Book Courier` (`/api/courier/shipments`) → `Upload Packing Video` (`/api/packing-video/upload`, `timeout: 2000ms`) → `Create Invoice` (`/api/accounting/invoices`) → `Classify Outcome`
- **False branch:** `Classify Rejected`
- **Converge:** `Notify Ops` (`/api/notifications/ops`) → `Respond Outcome`

## Live execution matrix (all 5 webhooks fired through n8n 3.4.3 → Mockoon)

| n8n Exec ID | Order ID | Scenario | n8n Status | Real Business Classification | Evidence / Discrepancy |
| --- | --- | --- | --- | --- | --- |
| `190` | `ORD-LIVE-1001` | `happy` | `success` | `verified_candidate` | `expected_total=150`, `invoice_total=150`, AWB + video + invoice present |
| `191` | `ORD-MISMATCH-1002` | `mismatch` | `success` | `partially_completed_mismatch` | **Silent business failure:** HTTP 200 with `expected_total=150` vs `observed_total=99` |
| `192` | `ORD-TIMEOUT-1003` | `timeout` | `success` | `unknown_timeout` | **Timeout-after-commit:** packing video delayed 4.2s > 2.0s client timeout (`2.368s` total); outcome preserved as unknown |
| `193` | `ORD-ACCTFAIL-1004` | `accounting_fail` | `success` | `failed_accounting` | Downstream HTTP `422`, `invoice_id=null` |
| `194` | `ORD-BAD-1005` | `reject` | `success` | `rejected` | Took `Order Valid?` false branch (`status_code=422`, `invalid_order_total`) |

## Key validation finding
All five executions (`190`–`194`) report `status=success` inside n8n and were synced live into FlowGuard (`/instances/a7b8d3c8-bc34-4732-98d5-d5a1ede34e1c`, **Workflows: 10, Executions: 9**). Only **1 of 5** (`190`) represents a healthy business outcome — directly demonstrating why FlowGuard separates technical execution status from verified business completion.

## Reproducing locally
```bash
mockoon-cli start --data testdata/demos/retail-fulfillment/mockoon-retail-api.json --port 3005 --hostname 0.0.0.0
# Import testdata/n8n/workflow-d-retail-fulfillment-mockoon.json into n8n and activate it.
# Fire POST http://127.0.0.1:5678/webhook/fg-retail-fulfillment with scenario in:
#   happy | mismatch | timeout | accounting_fail | reject
```
