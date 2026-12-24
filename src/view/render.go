// Package view compiles trusted HTML templates once and renders them concurrently.
// Callers supply ordinary data, not markup marked safe or executable templates.
package view

import (
	"bytes"
	"fmt"
	"html/template"
	"maps"
	"slices"
)

type Renderer struct {
	templates *template.Template
}

// New loads one named template per entry. Use {{template "part" .}} for includes.
func New(files map[string]string) (*Renderer, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("view: no templates")
	}
	templates := template.New("").Option("missingkey=error")
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if name == "" {
			return nil, fmt.Errorf("view: empty template name")
		}
		// Parse separately so definitions cannot silently replace another file.
		t, err := template.New(name).Parse(files[name])
		if err != nil {
			return nil, fmt.Errorf("view %q: %w", name, err)
		}
		if len(t.Templates()) != 1 {
			return nil, fmt.Errorf("view %q: use a separate entry for each template", name)
		}
		if _, err = templates.AddParseTree(name, t.Tree); err != nil {
			return nil, fmt.Errorf("view %q: %w", name, err)
		}
	}
	return &Renderer{templates: templates}, nil
}

// Render never returns a partially written template on execution errors.
func (r *Renderer) Render(name string, data any) (string, error) {
	var out bytes.Buffer
	if name == "" {
		return "", fmt.Errorf("view: empty template name")
	}
	if err := r.templates.ExecuteTemplate(&out, name, data); err != nil {
		return "", fmt.Errorf("view %q: %w", name, err)
	}
	return out.String(), nil
}
