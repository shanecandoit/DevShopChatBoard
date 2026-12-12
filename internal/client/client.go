// Package client serves the interactive DevShop workspace.
package client

import (
	"embed"
	"net/http"
)

//go:embed index.html app.css app.js
var assets embed.FS

func ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var name, kind string
	switch r.URL.Path {
	case "", "index.html":
		name, kind = "index.html", "text/html"
	case "app.css":
		name, kind = "app.css", "text/css"
	case "app.js":
		name, kind = "app.js", "text/javascript"
	default:
		http.NotFound(w, r)
		return
	}
	data, err := assets.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind+"; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	_, _ = w.Write(data)
}
