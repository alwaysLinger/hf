package status

import (
	"net/http"

	"github.com/hyperf/hf/web"
)

//hyperf:route GET /status/{name}
func Show(req *http.Request) (web.Response, error) {
	return web.JSON(http.StatusOK, map[string]string{
		"name":  req.PathValue("name"),
		"state": "ready",
	})
}
