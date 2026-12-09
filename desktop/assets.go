package main

import "embed"

//go:embed all:frontend_dist
var embeddedFrontend embed.FS

//go:embed build/appicon.png
var appIcon []byte
