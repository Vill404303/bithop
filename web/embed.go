package web

import (
	"embed"
	"io/fs"
)

//go:embed static/*
var staticAssets embed.FS

func StaticFS() fs.FS {
	sub, err := fs.Sub(staticAssets, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
