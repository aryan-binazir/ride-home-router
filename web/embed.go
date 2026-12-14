package web

import "embed"

//go:embed templates/*.html templates/partials/*.html
var Templates embed.FS

//go:embed static/manifest.json static/css/*.css static/js/*.js static/img/* static/fonts/*
var Static embed.FS
