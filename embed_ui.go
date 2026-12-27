package main

import (
	"embed"
	"io/fs"
)

//go:embed all:ui/dist
var embeddedUI embed.FS

func getEmbeddedUIFS() (fs.FS, error) {
	return fs.Sub(embeddedUI, "ui/dist")
}
