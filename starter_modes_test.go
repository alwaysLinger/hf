package hf

import (
	"go/build"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStarterClientComponents(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options ProjectOptions
		want    []string
	}{
		{"cache", ProjectOptions{With: []string{"cache"}}, []string{"database", "redis"}},
		{"cache and sentry", ProjectOptions{With: []string{"cache", "sentry"}}, []string{"database", "redis", "sentry"}},
		{"standalone cache", ProjectOptions{With: []string{"cache-store"}}, []string{"redis"}},
		{"registry", ProjectOptions{With: []string{"queue-core"}}, nil},
		{"streams", ProjectOptions{With: []string{"queue-redis"}}, []string{"queue"}},
		{"local schedule", ProjectOptions{With: []string{"schedule-local"}}, nil},
		{"combined", ProjectOptions{With: []string{"queue-redis", "cache-store", "schedule-local", "redis", "sentry"}}, []string{"queue", "redis", "sentry"}},
		{"queue", ProjectOptions{With: []string{"queue"}}, []string{"queue"}}, // imports Redis transitively
		{"service", ProjectOptions{Preset: "service"}, []string{"database", "queue", "redis"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, version := range []string{"", "v0.1.0-beta.1"} {
				opts := tc.options
				opts.Version = version
				root := filepath.Join(t.TempDir(), "project")
				if err := CreateProject(root, "example.org/starter", opts); err != nil {
					t.Fatal(err)
				}
				app, err := build.ImportDir(filepath.Join(root, "modules", "app"), 0)
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, pkg := range app.Imports {
					if name, ok := strings.CutPrefix(pkg, Framework+"/components/"); ok {
						got = append(got, name)
					}
				}
				if !slices.Equal(got, tc.want) {
					t.Fatalf("version %q imports %v, want %v", version, got, tc.want)
				}
			}
		})
	}
}
