// Package webassets embeds the static files served by FlowGuard. UI markup is
// compiled from templ components in web/templates.
package webassets

import "embed"

// FS holds the embedded static assets under static/.
//
//go:embed static/*
var FS embed.FS
