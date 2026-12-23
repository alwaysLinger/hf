// Command demo exercises a single in-memory app without binding a network port.
package main

import (
	"context"
	"fmt"
	core "g0e.local/core"
	"net/http/httptest"
	"strings"
)

func main() {
	e := new(core.Env)
	a, off, err := core.BuildGenerated(e)
	if err != nil {
		panic(err)
	}
	defer off()
	fmt.Println("startup", e.Read())
	e.Reset()
	c := context.WithValue(context.Background(), core.AuditKey{}, "http-1")
	w := httptest.NewRecorder()
	core.HTTP(a.Submit)(w, httptest.NewRequest("POST", "/submit", strings.NewReader(`{"id":"demo"}`)).WithContext(c))
	fmt.Printf("HTTP %d %s%v\n", w.Code, w.Body.String(), e.Read())
	e.Reset()
	out, err := a.Consume(context.WithValue(context.Background(), core.AuditKey{}, "worker-1"), core.Input{ID: "demo"})
	fmt.Println("duplicate", out, err, e.Read())
	e.Reset()
	off()
	fmt.Println("shutdown", e.Read())
}
