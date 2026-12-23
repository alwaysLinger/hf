package main

import (
	"embed"
	"testing"

	"example.org/hgc/scaffold"
)

//go:embed routes.txt zz_routes.go
var routeFiles embed.FS

func TestRoutesCurrent(t *testing.T) {
	if err := scaffold.Verify(routeFiles); err != nil {
		t.Fatal(err)
	}
}
