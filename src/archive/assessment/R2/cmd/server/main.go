// The two Go arms differ only in their object composition function.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"example.com/hf2/lead"
	"github.com/gogf/gf/v2/net/ghttp"
)

func fail(r *ghttp.Request, code int, reason string) {
	r.Response.WriteHeader(code)
	r.Response.WriteJson(map[string]string{"error": reason})
}

func main() {
	port, err := strconv.Atoi(os.Getenv("PORT"))
	if err != nil || port < 1 || port > 65535 || os.Getenv("DB_PATH") == "" {
		log.Fatal("set PORT and DB_PATH")
	}
	st, err := lead.Open(os.Getenv("DB_PATH"))
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()
	var svc lead.Service
	switch os.Getenv("MODE") {
	case "manual":
		svc = lead.Manual(st)
	case "generated":
		svc = lead.Generated(st)
	default:
		log.Fatal("MODE must be manual or generated")
	}
	s := ghttp.GetServer("hf2")
	s.SetAddr(fmt.Sprintf("127.0.0.1:%d", port))
	s.SetDumpRouterMap(false)
	s.SetAccessLogEnabled(false)
	s.SetLogStdout(false)
	s.SetGracefulShutdownTimeout(8)
	s.BindHandler("GET:/ping", func(r *ghttp.Request) {
		r.Response.WriteJson(map[string]bool{"ok": true})
	})
	s.BindHandler("POST:/submit", func(r *ghttp.Request) {
		var in lead.Input
		if err := json.Unmarshal(r.GetBody(), &in); err != nil {
			fail(r, 400, "invalid")
			return
		}
		ctx, cancel := context.WithTimeout(lead.WithCache(r.Context(), st), 6*time.Second)
		defer cancel()
		out, err := svc.Submit(ctx, in)
		if errors.Is(err, lead.ErrInvalid) {
			fail(r, 400, "invalid")
			return
		}
		if err != nil {
			fail(r, 500, "write")
			return
		}
		r.Response.WriteJson(out)
	})
	s.BindHandler("POST:/consume", func(r *ghttp.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		ok, err := st.ConsumeOne(ctx)
		if err != nil {
			fail(r, 500, "consume")
			return
		}
		r.Response.WriteJson(map[string]bool{"handled": ok})
	})
	if err := s.Start(); err != nil {
		log.Fatal(err)
	}
	ghttp.Wait()
}
