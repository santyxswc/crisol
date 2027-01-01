/*
 * @file pages.go
 * @brief Renders the HTML pages of the web page.
 * @author Santiago Caicedo
 */

package server

import (
	"bytes"
	"embed"
	"html/template"
	"log"
	"net/http"
	"strconv"
)

//go:embed pages
var pageFiles embed.FS

// pages are the templates, with the texts of the program escaped by html/template.
var pages = template.Must(template.New("").Funcs(template.FuncMap{
	"class":   class,
	"percent": percent,
	"miles":   thousands,
	"bar":     func(label string, n, of int, class string) bar { return bar{label, n, of, class} },
}).ParseFS(pageFiles, "pages/*.html"))

// bar is one line of the figures: how many of the tested defences.
type bar struct {
	Label string
	N, Of int
	Class string
}

// render writes a page with the given status.
func render(w http.ResponseWriter, status int, name string, data any) {
	var page bytes.Buffer
	if err := pages.ExecuteTemplate(&page, name, data); err != nil {
		log.Printf("page %s: %v", name, err)
		http.Error(w, "No se pudo armar la página.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = page.WriteTo(w) // the visitor may have left
}

// class is the CSS class of a state.
func class(s state) string {
	switch s {
	case done:
		return "ok"
	case failed:
		return "bad"
	}
	return "wait"
}

// percent is the part of a whole, for the width of a bar.
func percent(part, whole int) int {
	if whole <= 0 {
		return 0
	}
	return part * 100 / whole
}

// thousands writes a count with a dot between thousands, as the report does.
func thousands(n int) string {
	digits := strconv.Itoa(n)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "." + digits[i:]
	}
	return digits
}
