package feature

import (
	core "g0b.local/common"
	"net/http"
)

func post(m *http.ServeMux, path string, f core.Action) { m.HandleFunc("POST "+path, core.HTTP(f)) }
