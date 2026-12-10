// Package assets holds the design's image files that are built into the executable.
package assets

import _ "embed"

// The Menu bar item's icons, @2x: template images, which macOS tints for the menu bar.
var (
	//go:embed menubar-onTemplate@2x.png
	MenuBarOn []byte
	//go:embed menubar-offTemplate@2x.png
	MenuBarOff []byte
)
