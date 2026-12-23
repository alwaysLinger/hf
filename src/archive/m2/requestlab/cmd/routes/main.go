// Command routes records construction errors for the same inputs as register.php.
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"

	"example.org/hyperf-go/event"
	"example.org/hyperf-go/web"
)

type result struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func main() {
	inputs := map[string][][2]string{}
	if err := json.NewDecoder(os.Stdin).Decode(&inputs); err != nil {
		log.Fatal(err)
	}
	results := make(map[string]result)
	for id, list := range inputs {
		var routes []web.Route
		for _, pair := range list {
			routes = append(routes, web.Route{Method: pair[0], Pattern: pair[1], Handle: func(*http.Request) (web.Response, error) {
				return web.Text(200, ""), nil
			}})
		}
		_, err := web.NewServer(web.Options{Events: event.New(), Routes: web.Group("/root", nil, routes...), MaxJSONBytes: 1024})
		r := result{OK: err == nil}
		if err != nil {
			r.Error = err.Error()
		}
		results[id] = r
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		log.Fatal(err)
	}
}
