// Package web holds the static UI, embedded into the binary.
package web

import "embed"

//go:embed *.html *.css *.js *.png
var Files embed.FS
