# Diagrams

Mermaid sources kept in-repo. GitHub renders them; export to SVG/PNG only when a
release asset needs it.

## Architecture

```mermaid
flowchart LR
    U[Browser<br/>HTMX + templ] -->|HTTP| W
    N[Customer-owned n8n<br/>public API /api/v1] -->|poll metadata| I
    subgraph FG[FlowGuard Go binary]
        W[web] --> A[auth]
        W --> D[domain services]
        A --> S[storage<br/>pgx · sqlc · goose]
        D --> S
        D --> E[evaluator<br/>Go interface · built-ins]
        I[ingestion] --> S
        J[jobs<br/>River] --> S
        D --> O[observability<br/>slog · metrics]
    end
    S --> PG[(PostgreSQL<br/>state · inbox · jobs · audit)]
    E -. optional opt-in .-> L[LLM judge provider<br/>never on the critical path]
```

## Data model (current)

```mermaid
erDiagram
    users ||--o{ sessions : has
    users ||--o{ audit_events : acts_in
    users ||--o{ n8n_instances : creates
    n8n_instances ||--o{ n8n_workflows : discovers
    n8n_instances ||--o{ n8n_executions : polls
    users {
        uuid id PK
        text email
        text password_hash
        text role
        bool is_active
    }
    sessions {
        uuid id PK
        uuid user_id FK
        bytea token_hash
        timestamptz expires_at
    }
    audit_events {
        bigint id PK
        uuid actor_user_id FK
        text action
        jsonb metadata
        timestamptz occurred_at
    }
    n8n_instances {
        uuid id PK
        text base_url
        bytea api_key_ciphertext
        text status
        timestamptz last_synced_at
    }
    n8n_workflows {
        uuid id PK
        uuid instance_id FK
        text external_id
        bool is_present
    }
    n8n_executions {
        uuid id PK
        uuid instance_id FK
        text external_id
        text status
    }
```

## Event lifecycle

```mermaid
stateDiagram-v2
    [*] --> Received: durable insert (inbox)
    Received --> Processing: worker claims
    Processing --> Verified: contract passes
    Processing --> Failed: contract fails
    Processing --> Unknown: no conclusive evidence
    Unknown --> Verified: destination checked
    Unknown --> Failed: destination checked
    Failed --> [*]
    Verified --> [*]
```

## Recovery lifecycle

```mermaid
stateDiagram-v2
    [*] --> Detected: incident created
    Detected --> Classified: replay safety assessed
    Classified --> PlanProposed
    PlanProposed --> AwaitingApproval: Class 3 / unsafe
    PlanProposed --> Executing: Class 1 safe
    AwaitingApproval --> Executing: human approves
    AwaitingApproval --> Abandoned: rejected
    Executing --> Verifying: postcondition check
    Verifying --> Resolved
    Verifying --> Unknown: verification inconclusive
    Unknown --> Executing: re-check destination
    Resolved --> [*]
    Abandoned --> [*]
```

## Screenshots

Real captures live in [`../screenshots/`](../screenshots/README.md).
