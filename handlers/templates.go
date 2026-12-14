package handlers

import (
	"bytes"
	"html/template"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// templateCache holds parsed page templates. Pages used to re-read and
// re-parse their files from disk on every request (and template.Must panicked
// on a bad file). Set TEMPLATE_RELOAD=true in development to pick up edits
// without restarting.
var templateCache sync.Map // string -> *template.Template

func templateReload() bool { return os.Getenv("TEMPLATE_RELOAD") == "true" }

// loadTemplate parses files (plus every partial) once with the shared funcMap.
func loadTemplate(files ...string) (*template.Template, error) {
	key := strings.Join(files, "|")
	if !templateReload() {
		if t, ok := templateCache.Load(key); ok {
			return t.(*template.Template), nil
		}
	}
	t, err := template.New(filepath.Base(files[0])).Funcs(funcMap).ParseFiles(files...)
	if err != nil {
		return nil, err
	}
	if partials, _ := filepath.Glob("templates/partials/*.html"); len(partials) > 0 {
		if t, err = t.ParseFiles(partials...); err != nil {
			return nil, err
		}
	}
	templateCache.Store(key, t)
	return t, nil
}

// renderPage executes entry from the template set built from files. Output is
// buffered so a template error produces a clean 500 instead of half a page.
func renderPage(w http.ResponseWriter, entry string, data interface{}, files ...string) {
	t, err := loadTemplate(files...)
	if err != nil {
		log.Printf("Error parsing template %v: %v", files, err)
		http.Error(w, "Unable to render page", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, entry, data); err != nil {
		log.Printf("Error rendering template %v: %v", files, err)
		http.Error(w, "Unable to render page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}
