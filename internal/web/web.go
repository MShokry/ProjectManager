// Package web holds the embedded dashboard.
package web

import "embed"

// Static is the dashboard: plain HTML, CSS and JavaScript.
//
//go:embed static
var Static embed.FS
