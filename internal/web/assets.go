package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed assets/*
var assetFiles embed.FS

// iconSprite is the Solar icon sprite. Every document carries it once, so that
// an icon is a same-document <use> that needs no request and no CSP exception.
var iconSprite = func() string {
	sprite, err := assetFiles.ReadFile("assets/icons.svg")
	if err != nil {
		panic(err)
	}
	return string(sprite)
}()

// assetVersions is a content hash of each asset, by file name.
var assetVersions = fingerprints()

func fingerprints() map[string]string {
	entries, err := assetFiles.ReadDir("assets")
	if err != nil {
		panic(err)
	}
	versions := make(map[string]string, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		content, err := assetFiles.ReadFile("assets/" + entry.Name())
		if err != nil {
			panic(err)
		}
		sum := sha256.Sum256(content)
		versions[entry.Name()] = hex.EncodeToString(sum[:8])
	}
	return versions
}

// assetURL is the address of an asset. It changes with the content, so a
// browser can keep the file and a new release is still seen at once.
func assetURL(base, name string) string {
	return base + "/assets/" + name + "?v=" + assetVersions[name]
}

// assets serves the embedded files. Pages are never cached; an asset under its
// current version is, so that a change of page does not wait for the
// stylesheet and the scripts again.
func assets() http.Handler {
	files, err := fs.Sub(assetFiles, "assets")
	if err != nil {
		panic(err)
	}
	server := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		version, ok := assetVersions[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("v") == version {
			w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		}
		server.ServeHTTP(w, r)
	})
}
