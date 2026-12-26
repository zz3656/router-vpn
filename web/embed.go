// Package web embeds the panel's static frontend files into the binary.
package web

import "embed"

// FS holds index.html and assets/ as shipped inside the binary.
//
//go:embed index.html assets
var FS embed.FS
