// Package web holds the pages of the dashboard. They are plain HTML, CSS and
// JavaScript, so there is nothing to build, and they load nothing from the
// internet.
package web

import "embed"

// Files are the pages.
//
//go:embed *.html *.css *.js *.svg
var Files embed.FS
