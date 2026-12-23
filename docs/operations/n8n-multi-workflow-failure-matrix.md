# Multi-Workflow n8n Production Failure Matrix (Live Mockoon E2E)

**Date:** 2026-12-23
**Environment:** FlowGuard (`:8080`) · n8n 3.4.3 (`:5678`) · Mockoon CLI (`:3005` / `:3006`) · PostgreSQL 17

Following research into the most common real-world n8n production failure modes,
FlowGuard was tested against **4 distinct multi-node n8n workflow archetypes**
and **15 live webhook scenarios**, programmatically cross-checking every JSON
response and downstream outcome.

## Fixtures & Mockoon Specs
- **Retail Fulfillment (`workflow-d`):** [`workflow-d-retail-fulfillment-mockoon.json`](../../testdata/n8n/workflow-d-retail-fulfillment-mockoon.json) · [`mockoon-retail-api.json`](../../testdata/demos/retail-fulfillment/mockoon-retail-api.json)
- **CRM Batch Sync (`workflow-e`):** [`workflow-e-crm-batch-sync-mockoon.json`](../../testdata/n8n/workflow-e-crm-batch-sync-mockoon.json)
- **LLM Triage (`workflow-f`):** [`workflow-f-llm-triage-mockoon.json`](../../testdata/n8n/workflow-f-llm-triage-mockoon.json)
- **Payment Webhook (`workflow-g`):** [`workflow-g-payment-webhook-mockoon.json`](../../testdata/n8n/workflow-g-payment-webhook-mockoon.json)
- **Failure Suite Mockoon API:** [`mockoon-failure-suite.json`](../../testdata/demos/failure-suite/mockoon-failure-suite.json)

## Cross-Checked Results (15 / 15 PASS)

| Workflow | Failure Mode Researched | Scenario | n8n HTTP | Verified JSON Classification | Cross-Check Assertion |
| --- | --- | --- | --- | --- | --- |
| `fg-demo-d-retail-fulfillment-mockoon` | Happy path | `happy` | `200` | `verified_candidate` | `expected_total == invoice_total == 150`, AWB + video + invoice |
| `fg-demo-d-retail-fulfillment-mockoon` | Silent HTTP 200 mismatch | `mismatch` | `200` | `partially_completed_mismatch` | `discrepancy.category=field_mismatch` (`150` vs `99`) |
| `fg-demo-d-retail-fulfillment-mockoon` | Timeout-after-commit | `timeout` | `200` | `unknown_timeout` | `packing_video_ref=null`, 4.2s > 2.0s client timeout |
| `fg-demo-d-retail-fulfillment-mockoon` | Downstream permanent 422 | `accounting_fail` | `200` | `failed_accounting` | `invoice_id=null`, `status=422` |
| `fg-demo-d-retail-fulfillment-mockoon` | Validation rejection branch | `reject` | `200` | `rejected` | `status_code=422`, `invalid_order_total` |
| `fg-demo-e-crm-batch-sync-mockoon` | Healthy batch sync | `healthy` | `200` | `verified_batch` | `synced_count=3`, `rate_limited_count=0` |
| `fg-demo-e-crm-batch-sync-mockoon` | **Green Success on Empty (`[]`)** | `empty` | `200` | `silent_empty_source` | `total=0`, warning emitted instead of false success |
| `fg-demo-e-crm-batch-sync-mockoon` | **Partial Batch HTTP 429** | `partial_429` | `200` | `partially_synced_rate_limited` | `synced_count=2` (`CRM-OK-1`, `CRM-OK-3`), `rate_limited_count=1` (`CRM-RATE-2`, `Retry-After: 1`) |
| `fg-demo-f-llm-triage-mockoon` | Clean structured JSON | `valid` | `200` | `valid_structured_output` | `parsed.priority="medium"` |
| `fg-demo-f-llm-triage-mockoon` | **Triple-backtick markdown poisoning** | `markdown_fenced` | `200` | `recovered_from_markdown` | Fences stripped, `parsed.priority="high"` |
| `fg-demo-f-llm-triage-mockoon` | **Empty / safety-filtered LLM output** | `empty_safety` | `200` | `failed_empty_response` | `finish_reason="content_filter"`, `parsed=null` |
| `fg-demo-f-llm-triage-mockoon` | **Truncated invalid JSON** | `truncated_json` | `200` | `failed_invalid_json` | `JSON.parse` failure captured cleanly |
| `fg-demo-f-llm-triage-mockoon` | **Schema drift (missing field)** | `schema_drift` | `200` | `failed_schema_drift` | `missing_fields=["priority"]` |
| `fg-demo-g-payment-webhook-mockoon` | Fresh payment delivery | `duplicate="false"` | `200` | `charged_once` | `amount=4999`, `ledger_tx_id` created |
| `fg-demo-g-payment-webhook-mockoon` | **Duplicate webhook replay** | `duplicate="true"` | `200` | `deduplicated_no_side_effect` | `existing_tx_id="TX-ORIG-901"`, no second ledger write |

## FlowGuard live sync verification
Screenshot: [`docs/screenshots/instance-detail-failure-suite.png`](../screenshots/instance-detail-failure-suite.png) — all four workflows (`fg-demo-d`, `fg-demo-e`, `fg-demo-f`, `fg-demo-g`) synced live into FlowGuard with exact execution counts and timestamps.

## Honest bug caught during testing
During the initial run, `POST /api/payments/ledger` in Mockoon returned a Handlebars parse error because `{{body 'amount'}}}` had three closing braces with no space. Inspecting the real n8n execution error caught it immediately, fixed to `{{body 'amount'}} }`, and re-verified both payment webhook paths.
