# ADR-0010 — templ components for the server-rendered UI

- Status: Accepted (supersedes ADR-0006)
- Date: 2026-12-20
- Deciders: FlowGuard engineering

## Context

ADR-0006 chose `html/template` for the initial Foundation milestone to avoid a
code-generation dependency. The product direction now fixes the UI stack as
**HTMX + templ**: FlowGuard is growing from a small status dashboard into
contract editing, Test Lab results, failure diagnosis and recovery workflows
with repeated typed components (forms, tables, banners, badges, status panels).
Those benefit from compile-time component composition and typed props rather
than runtime template lookups and untyped `map[string]any` data.

## Decision

Use `github.com/a-h/templ` (pinned to `v0.3.1118`) with HTMX 2 for the
server-rendered UI:

- Component sources live in `web/templates/*.templ` with props in
  `web/templates/types.go`.
- Generated `*_templ.go` files are committed so `go build` works without the
  generator installed.
- `make generate` runs `templ generate` and `sqlc generate`; CI regenerates both
  and fails on drift.
- Components render into an intermediate buffer before writing the response, so
  a render error cannot emit half a page or corrupt headers.
- Static assets remain embedded from `web/static` (`app.css`, vendored HTMX).
- User data flows through templ's contextual escaping; no raw HTML from user
  input is emitted.

## Consequences

- Typed component APIs and compile-time checks catch markup/data mistakes that
  `html/template` only surfaces at render time.
- Contributors need the templ CLI to edit `.templ` files, but not to build or
  run FlowGuard because generated files are committed and CI checks drift.
- Adds one build-time dependency plus the small `github.com/a-h/templ` runtime
  package. Vulnerability scanning covers both.
- ADR-0006 is retained as history and marked superseded.
