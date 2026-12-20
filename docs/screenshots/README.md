# Screenshots and visual assets

Only real captures from the running application are committed here. A mockup is
never presented as a product screenshot; pending assets are listed as pending.

| Asset | Required by | Status |
| --- | --- | --- |
| `dashboard.png` | Reliability overview | ✅ captured 2026-12-20 |
| `instances.png` | n8n connection management | ✅ captured 2026-12-20 |
| `instance-detail.png` | Workflow inventory + executions | ✅ captured 2026-12-20 |
| Test Lab | Contract test results | ⏳ pending Milestone 3 |
| Failure debugging interface | Incident diagnosis | ⏳ pending Milestone 4 |
| Recovery interface | Recovery review/approval | ⏳ pending Milestone 4 |
| Architecture diagram | Mermaid in `README.md` / `docs/diagrams/` | ✅ source (SVG export pending) |
| Installation walkthrough | Getting started | ⏳ pending (captions + recording) |
| Demo recording (60–120 s) | README / release | ⏳ pending |

Capture procedure: run the compose stack with a connected n8n instance, sign in
as the owner, and screenshot at 1440×900 with Playwright. Credentials come from
`.env` and are never printed; API keys are never rendered by the UI.
