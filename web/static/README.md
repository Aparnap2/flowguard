# Vendored static assets

- `htmx.min.js` — HTMX 2.0.4, BSD 2-Clause, https://htmx.org/. Vendored so the
  application never depends on a CDN at runtime.
- `app.css` — hand-written FlowGuard styles (no build pipeline).

Update procedure: download the pinned version, verify its checksum against the
upstream release, replace the file, and record the change in the commit message.
