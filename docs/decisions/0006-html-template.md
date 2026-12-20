# ADR-0006 — html/template (not templ) for the initial release

- Status: Superseded by ADR-0010 (2026-12-20)
- Date: 2026-12-20

## Context

The design note allows `templ` or `html/template`. `templ` gives component-style
templates and compile-time checks but requires a code-generation toolchain and
committed generated files. `html/template` is in the standard library, provides
contextual auto-escaping, and keeps the build to `go build`.

FlowGuard's UI is small and server-rendered: a login page, a dashboard, a few
partials and later lists/forms. It does not need a component DSL.

## Decision

Use `html/template` with embedded templates and small render helpers. Keep
handlers template-agnostic so a later migration to templ is mechanical.

## Consequences

- Zero codegen dependency; reproducible builds with only the Go toolchain.
- Fewer dependencies (security and maintenance surface).
- Template errors surface at runtime; mitigated by a startup template parse and
  a render smoke test for every page.
- Revisit if template composition becomes unwieldy (Milestone 3).
