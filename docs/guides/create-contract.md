# Create a contract

Status: **evaluator available; contract editor planned (Milestone 3).**

A Workflow Contract declares what a correct business result looks like for a
workflow: expected input/output schemas, business invariants, preconditions,
postconditions, dependency expectations, SLO, replay-safety class and required
evidence.

## What exists today

`internal/evaluator` implements the deterministic rule engine contracts will
use. A rule is one of:

| Kind | Fields | Meaning |
| --- | --- | --- |
| `schema` | `schema` (JSON Schema) | Output/input must validate |
| `exact` | `expected` | Deep-equal after JSON normalization |
| `regex` | `pattern` | String target must match |
| `business_rule` | `conditions` | Declarative predicates over dot paths |

Business-rule operators: `exists`, `not_exists`, `eq`, `ne`, `gt`, `gte`, `lt`,
`lte`, `contains`, `in`, `matches`. Each rule targets `output` by default or
`input` explicitly.

Example rule set (the shape the Test Lab will store):

```json
[
  {
    "id": "invoice-shape",
    "kind": "schema",
    "schema": {
      "type": "object",
      "required": ["invoice_id", "total"],
      "properties": {
        "invoice_id": {"type": "string", "minLength": 1},
        "total": {"type": "number", "minimum": 0}
      }
    }
  },
  {
    "id": "invoice-business",
    "kind": "business_rule",
    "conditions": [
      {"path": "invoice_id", "op": "matches", "value": "^INV-[0-9]+$"},
      {"path": "total", "op": "lt", "value": 100000}
    ]
  }
]
```

Rules fail closed: an invalid rule, an unknown operator or an unsupported kind
is an error, never a pass. An optional LLM-as-judge rule (`llm_judge`) only runs
when a judge provider is explicitly configured; it can never change
deterministic results.

## What arrives in Milestone 3

- Contract CRUD (PostgreSQL) with versions.
- Fixtures (input/output samples) and a runner against real executions.
- A contract editor and result view in the UI.
- Regression detection against the last passing run.

Until then, see [`../domain-model.md`](../domain-model.md) and the
[Test strategy](../test-strategy.md).
