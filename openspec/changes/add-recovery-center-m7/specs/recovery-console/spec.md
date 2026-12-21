# Recovery Console Capability

## ADDED Requirements

### Requirement: Bounded Recovery Center queue

The system SHALL provide an authenticated server-rendered Recovery Center listing
recent business operations that may require diagnosis or recovery, with state,
checkpoint summary, active plan status, latest recovery attempt, and latest
reconciliation outcome. The list SHALL be bounded and avoid unbounded or N+1
queries, and SHALL show explicit empty and error states.

#### Scenario: Operator sees unknown operations needing review
- **WHEN** an authenticated user opens `/recovery`
- **THEN** operations in non-verified/recovery-relevant states are listed in deterministic order with bounded size

#### Scenario: Empty queue
- **WHEN** no operations match the selected filter
- **THEN** the page renders an explicit empty state rather than a blank or broken table

### Requirement: Recovery detail shows durable evidence and history

The system SHALL provide an operation detail page showing identity, current
state and version, checkpoints, safety classification and planned action/reason,
immutable plans, recovery attempts, reconciliation history, and transition
history. Displayed values SHALL be escaped and bounded; secrets and raw internal
errors SHALL never be rendered.

#### Scenario: Detail shows refusal and history
- **WHEN** a user opens an operation with a failed recovery attempt and an expired plan
- **THEN** the page shows the failure classification and terminal plan/attempt history without overwriting prior rows

#### Scenario: Evidence is bounded
- **WHEN** a reconciliation or checkpoint evidence document is large
- **THEN** the page renders a bounded, escaped summary rather than an unbounded payload

### Requirement: Dry-run and plan creation through the recovery service

The system SHALL let authenticated users preview classification without
persistence and let owner/admin users create a recovery plan through the M6
recovery service. Plan creation SHALL NOT bypass the one-active-plan rule,
immutable content hash, policy version, or expiry.

#### Scenario: Dry run does not persist
- **WHEN** an authenticated user submits the dry-run action
- **THEN** the classification preview is shown and no recovery plan or audit mutation is created

#### Scenario: Plan creation conflict
- **WHEN** an active plan already exists for the operation
- **THEN** the handler returns a safe conflict message and no second active plan is created

### Requirement: Server-side role authorization for recovery mutations

The system SHALL require `owner` or `admin` for plan creation, approval,
execution, and reconciliation actions, enforced server-side on every request.
`member` and `viewer` SHALL have read-only access. All state-changing routes
SHALL require the existing CSRF protection.

#### Scenario: Viewer mutation denied
- **WHEN** a viewer posts a plan approval request with a valid CSRF token
- **THEN** the request is rejected with 403 and the plan and audit state are unchanged

#### Scenario: Member approval denied
- **WHEN** a member posts an approval or execution request
- **THEN** the request is rejected server-side even if the UI is modified

#### Scenario: CSRF required
- **WHEN** an owner/admin posts a mutation without a valid CSRF token
- **THEN** the request is rejected and no recovery state changes

### Requirement: Guarded approval and execution preserve M6 invariants

Approval SHALL submit the expected plan version and execute only through the M6
service. Execution SHALL require an approved, unexpired plan and SHALL surface
stale-version, expired, in-progress, lease, budget, and conditional-idempotency
errors without mutating state on failure. Conditional plans SHALL require an
explicit idempotency key. Replay actions with no registered executor SHALL fail
closed and SHALL NOT be presented as successful recovery.

#### Scenario: Stale plan version
- **WHEN** an owner/admin approves a plan using an outdated version
- **THEN** the handler reports a safe conflict and the stored plan remains unchanged

#### Scenario: Conditional replay needs key
- **WHEN** an owner/admin executes a conditional plan without an idempotency key
- **THEN** execution is rejected before any attempt is persisted

#### Scenario: Unregistered replay executor
- **WHEN** an owner/admin attempts to execute a replay action and no executor is registered
- **THEN** the page explicitly reports the fail-closed rejection and does not claim success

#### Scenario: Reconciliation is read-only
- **WHEN** an owner/admin triggers reconciliation
- **THEN** only the bounded read-only reconciliation service runs and its outcome/history is recorded

### Requirement: Audit attribution and safe error presentation

Every recovery mutation SHALL derive actor identity from the authenticated
session and persist `UserID`, IP, and request ID with M6 audit events. Handler
errors SHALL render safe messages without stack traces or internal details.

#### Scenario: Actor attribution
- **WHEN** an authenticated admin creates or approves a plan
- **THEN** the corresponding audit event records that user's ID and request metadata

#### Scenario: Internal error hidden
- **WHEN** the storage layer fails during a recovery request
- **THEN** the user sees a generic service error and no internal error text is rendered


### Requirement: Explicit verification scope and non-false-confidence presentation

The Recovery Center SHALL distinguish recorded execution/evidence evidence from
independent external-provider state verification and ongoing cross-system
consistency. It SHALL provide deterministic next-step guidance for each
classification and SHALL NOT imply that local classification or the built-in
`checkpoint-evidence/v1` reconciliation strategy queried external providers or
proves business success.

#### Scenario: Local evidence reconciliation scope is shown
- **WHEN** a user opens an operation detail page
- **THEN** the page states that `checkpoint-evidence/v1` checks recorded checkpoints only, does not query external providers, and a `verified` outcome is not independent proof of external state

#### Scenario: Unknown external outcome guidance
- **WHEN** the deterministic classification action is `reconcile_external_state`
- **THEN** the page explains that read-only reconciliation checks local evidence only and instructs the operator to verify the external provider directly before manual action

#### Scenario: Unimplemented capability is not implied
- **WHEN** a user views the recovery detail page
- **THEN** the page explicitly lists external state verification, cross-system consistency assessment, drift detection, and compensation as not implemented in this milestone
