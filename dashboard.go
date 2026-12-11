package main

import (
	"bytes"
	_ "embed"
	"net/http"
	"time"
)

//go:embed dashboard/index.html
var dashboardHTML []byte

//go:embed dashboard/styles.css
var dashboardCSS []byte

//go:embed dashboard/app.js
var dashboardJS []byte

func asset(contentType string, data []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}
}
