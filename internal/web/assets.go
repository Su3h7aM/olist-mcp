package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed assets/*
var assetFiles embed.FS

func assets() http.Handler {
	files, err := fs.Sub(assetFiles, "assets")
	if err != nil {
		panic(err)
	}
	return http.FileServerFS(files)
}
