package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"github.com/hyperf/hf/src/internal/compiler"
)

//go:embed app_help.go.tmpl
var appHelpSource string

const appHelpFile = "000_hf_app_help.go"

type appRoute struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

type appHelp struct {
	Commands   []compiler.CommandHelp
	ShowRoutes bool
	Routes     []appRoute
}

func applicationHelp(plan *compiler.Plan) (appHelp, error) {
	h := appHelp{Commands: plan.CommandHelp()}
	for i, c := range h.Commands {
		if c.Usage == "" {
			h.Commands[i].Usage = c.Name + " [ARG...]"
		}
	}
	routeIndex, exists := slices.BinarySearchFunc(h.Commands, "describe:routes", func(c compiler.CommandHelp, name string) int {
		return strings.Compare(c.Name, name)
	})
	if !exists {
		routes, err := declaredRoutes(plan)
		if err != nil {
			return appHelp{}, err
		}
		h.ShowRoutes = true
		for _, r := range routes {
			h.Routes = append(h.Routes, appRoute{r.Method, r.Path})
		}
		h.Commands = slices.Insert(h.Commands, routeIndex, compiler.CommandHelp{
			Name: "describe:routes", Summary: "List declared HTTP routes without starting the application.", Usage: "describe:routes [--json]",
		})
	}
	// serve is the default action, ahead of the sorted application commands.
	h.Commands = slices.Insert(h.Commands, 0, compiler.CommandHelp{
		Name: "serve", Summary: "Start the HTTP server (default with no arguments).",
		Usage: "serve [address]", Example: "serve 127.0.0.1:9501",
	})
	return h, nil
}

// Add one virtual source file to package main. Keep both the backing file and
// the overlay out of the application, including its embed patterns and dist.
func buildExecutable(root, output string, plan *compiler.Plan, usesAOP bool) error {
	help, err := applicationHelp(plan)
	if err != nil {
		return err
	}
	virtual := filepath.Join(root, appHelpFile)
	if _, err := os.Lstat(virtual); err == nil {
		return fmt.Errorf("hf build: refusing to shadow %s", virtual)
	} else if !os.IsNotExist(err) {
		return err
	}
	// An explicit build flag would silently replace the user's overlay or
	// toolexec and compile different sources than the assembly check inspected.
	flags, err := goOutput(root, "env", "GOFLAGS")
	if err != nil {
		return err
	}
	for _, flag := range strings.Fields(string(flags)) {
		trimmed := strings.TrimLeft(flag, "'\"-")
		if strings.HasPrefix(trimmed, "overlay=") {
			return errors.New("hf build: cannot combine GOFLAGS -overlay with application help")
		}
		if usesAOP && (trimmed == "toolexec" || strings.HasPrefix(trimmed, "toolexec=")) {
			return errors.New("hf build: cannot combine GOFLAGS -toolexec with compile-time AOP")
		}
	}
	tmp, err := os.MkdirTemp("", "hf-help-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	t, err := template.New("app help").Parse(appHelpSource)
	if err != nil {
		return err
	}
	var src bytes.Buffer
	if err := t.Execute(&src, help); err != nil {
		return err
	}
	actual := filepath.Join(tmp, appHelpFile)
	if err := os.WriteFile(actual, src.Bytes(), 0600); err != nil {
		return err
	}
	data, err := json.Marshal(map[string]map[string]string{"Replace": {virtual: actual}})
	if err != nil {
		return err
	}
	overlay := filepath.Join(tmp, "overlay.json")
	if err := os.WriteFile(overlay, data, 0600); err != nil {
		return err
	}
	buildArgs := []string{"build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-overlay=" + overlay}
	if usesAOP {
		flag, err := aopToolexecFlag(root, "", "-mod=readonly")
		if err != nil {
			return err
		}
		buildArgs = append(buildArgs, flag)
	}
	buildArgs = append(buildArgs, "-o", output, ".")
	_, err = goOutput(root, buildArgs...)
	return err
}
