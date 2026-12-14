package web

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
)

const SharedTemplates = AuthHeadTemplate + `{{define "app-head"}}
{{template "auth-head" .}}
<link rel="icon" type="image/png" sizes="32x32" href="{{asset "img/favicon.png"}}">
<link rel="icon" type="image/svg+xml" sizes="any" href="{{asset "img/favicon.svg"}}">
<link rel="apple-touch-icon" sizes="180x180" href="{{asset "img/apple-touch-icon.png"}}">
<link rel="manifest" href="{{asset "manifest.json"}}">
{{end}}
{{define "brand-mark"}}<img class="brand-mark" src="{{asset "img/apple-touch-icon.png"}}" width="36" height="36" alt="">{{end}}`

func AssetURL(name string) string {
	return assetURLs[name]
}

var assetURLs = func() map[string]string {
	urls := make(map[string]string)
	err := fs.WalkDir(Static, "static", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		content, err := Static.ReadFile(path)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(content)
		urls[path[len("static/"):]] = fmt.Sprintf("/%s?v=%x", path, digest[:12])
		return nil
	})
	if err != nil {
		panic(err)
	}
	return urls
}()
