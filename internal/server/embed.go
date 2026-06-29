package server

import "embed"

// StaticFS holds the embedded labelgui SPA assets (internal/server/static/**).
// Co-located with the static dir because go:embed can only reach files in the
// embedding file's own directory tree. main.go builds an fs.Sub of this.
//
//go:embed static
var StaticFS embed.FS
