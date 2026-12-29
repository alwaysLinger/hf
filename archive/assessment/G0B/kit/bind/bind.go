// Package bind is the small, generator-free control. All calls are typed.
package bind

import (
	core "g0b.local/common"
	"net/http"
)

type Router struct{ *http.ServeMux }

func New() Router                                     { return Router{http.NewServeMux()} }
func (m Router) Post(path string, action core.Action) { m.HandleFunc("POST "+path, core.HTTP(action)) }
