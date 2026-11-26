// Package assets holds the Wraith mascot used by the tray and the repository
// documentation. The PNGs are embedded so a single binary is self-contained.
package assets

import _ "embed"

// IconPNG is the full-colour 64x64 ghost.
//
//go:embed icon.png
var IconPNG []byte

// IconTemplatePNG is the same ghost as a white-on-alpha template for the macOS
// menu bar.
//
//go:embed icon-template.png
var IconTemplatePNG []byte
