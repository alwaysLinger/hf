package checkout

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	wire "github.com/gorilla/websocket"
	ws "github.com/huangdijia/hyperf-go/src/websocket"
)

func TestPortalDisabled(t *testing.T) {
	t.Setenv("HF_PORTAL_TENANT", "")
	p, err := PortalForOrders(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := QueryOrder(httptest.NewRequest("POST", "/graphql", nil), p)
	if res.Status != 404 || err != nil {
		t.Fatal(res, err)
	}
	if _, err := Realtime(t.Context(), []string{"127.0.0.1:0"}, p); err == nil {
		t.Fatal("enabled")
	}
}

func TestOpenAPI(t *testing.T) {
	for _, service := range []string{"orders", "portal"} {
		doc, err := OpenAPI(t.Context(), []string{service})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join("../../../plans/m6", service+".openapi.json")
		b, err := os.ReadFile(path)
		if err != nil || doc+"\n" != string(b) {
			t.Fatal("contract drift", service, err)
		}
	}
}

func shopListener(t *testing.T, bin, mode string) (string, func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 24*time.Second)
	cmd := exec.CommandContext(ctx, bin, mode, "127.0.0.1:0")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		defer cancel()
		_ = cmd.Process.Signal(syscall.SIGTERM)
		if err := cmd.Wait(); err != nil {
			t.Error(mode, err)
		}
	}
	t.Cleanup(stop)
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "LISTEN 127.0.0.1:") {
		t.Fatal(line, err)
	}
	return strings.TrimSpace(strings.TrimPrefix(line, "LISTEN ")), stop
}

func TestLivePortal(t *testing.T) {
	bin := os.Getenv("M6_SHOP")
	if bin == "" {
		t.Skip("requires shop, empty lab MySQL and Redis")
	}
	t.Setenv("HF_PORTAL_TENANT", "demo")
	host, stopHTTP := shopListener(t, bin, "serve")
	post := func(path, body string, status int) map[string]any {
		t.Helper()
		c := http.Client{Timeout: 6 * time.Second}
		res, err := c.Post("http://"+host+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		var out map[string]any
		if err != nil || res.StatusCode != status || json.Unmarshal(b, &out) != nil {
			t.Fatalf("%d %s %v", res.StatusCode, b, err)
		}
		return out
	}
	const id = "9007199254741681"
	const amount = "1234567890123456.7890"
	const note = "<em>演示</em>"
	body := `{"id":"` + id + `","amount":"` + amount + `","note":"` + note + `","tenant":"demo","placed_at":"2024-02-29 23:59:59.123456","payload":{},"version":1}`
	post("/orders", body, 201)
	post("/orders", strings.NewReplacer(id, "9007199254741682", "demo", "other").Replace(body), 201)
	post("/orders", strings.Replace(body, amount, "1.0", 1), 422)
	result := post("/graphql", `{"query":"query Get($id:String!){ a:order(id:$id){id amount note} b:order(id:$id){id} hidden:order(id:\"9007199254741682\"){id} bad:order(id:\"01\"){id}}","variables":{"id":"`+id+`"}}`, 200)
	data := result["data"].(map[string]any)
	row := data["a"].(map[string]any)
	if row["id"] != id || row["amount"] != amount || row["note"] != note || data["b"].(map[string]any)["id"] != id || len(data) != 4 || data["hidden"] != nil || data["bad"] != nil || len(result["errors"].([]any)) != 1 {
		t.Fatal(result)
	}
	stopHTTP()
	t.Log("HTTP orders 201/422; GraphQL exact BIGINT + DECIMAL, repeated aliases, tenant excluded and partial field error")
	run := func(args ...string) []byte {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
		if err != nil {
			t.Fatal(string(out), err)
		}
		return out
	}
	for _, name := range []string{"orders", "portal"} {
		doc := run("openapi", name)
		want, err := OpenAPI(t.Context(), []string{name})
		if err != nil || string(doc) != want+"\n" {
			t.Fatal(string(doc), err)
		}
	}
	dir := t.TempDir()
	run("receipt", id, "zh_CN", dir)
	html, err := os.ReadFile(filepath.Join(dir, id+".html"))
	if err != nil || !bytes.Contains(html, []byte("订单 "+id)) || !bytes.Contains(html, []byte("&lt;em&gt;演示&lt;/em&gt;")) || !bytes.Contains(html, []byte(amount)) {
		t.Fatal(err, string(html))
	}
	t.Log("two OpenAPI contracts and localized, escaped receipt on disk")
	host, stop := shopListener(t, bin, "realtime")
	open := func(path string) *ws.Conn {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		c, err := ws.Dial(ctx, "ws://"+host+path, nil, ws.Options{ReadTimeout: 5 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	send := func(c *ws.Conn, s string) {
		if err := c.Write(ws.Message{Data: []byte(s)}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(c *ws.Conn) string {
		m, err := c.Read()
		if err != nil {
			t.Fatal(err)
		}
		return string(m.Data)
	}
	plain := open("/ws")
	send(plain, `"`+id+`"`)
	expected, _ := json.Marshal(row)
	if got := read(plain); got != string(expected) {
		t.Fatal(got)
	}
	ioClient := open("/socket.io/?EIO=3&transport=websocket")
	if !strings.HasPrefix(read(ioClient), "0{") || read(ioClient) != "40" {
		t.Fatal("handshake")
	}
	send(ioClient, "40/orders,")
	if got := read(ioClient); got != "40/orders," {
		t.Fatal(got)
	}
	send(ioClient, `42/orders,7["find","`+id+`"]`)
	if got := read(ioClient); got != "43/orders,7["+string(expected)+"]" {
		t.Fatal(got)
	}
	stop()
	for _, c := range []*ws.Conn{plain, ioClient} {
		_, err := c.Read()
		var closeErr *wire.CloseError
		if !errors.As(err, &closeErr) || closeErr.Code != 1001 {
			t.Fatal("drain", err)
		}
	}
	t.Log("same order over WebSocket and Socket.IO ACK; SIGTERM drained both with 1001")
}
