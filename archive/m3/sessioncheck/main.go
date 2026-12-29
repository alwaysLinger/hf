// This test program reads a versioned, synthetic projection only. The native
// session blob is inspected for format and length; no PHP decoder is used.
package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type M = map[string]any

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func check(ok bool, reason string) {
	if !ok {
		panic(reason)
	}
}

// Small, bounded RESP2 client for the isolated keyspace, unauthenticated
// test Redis on loopback only. No server-provided command names.
type redis struct{ addr, prefix string }

func (r redis) command(op, key string, args ...string) string {
	c, err := net.DialTimeout("tcp", r.addr, 3*time.Second)
	must(err)
	defer c.Close()
	must(c.SetDeadline(time.Now().Add(3 * time.Second)))
	var b strings.Builder
	parts := append([]string{op, r.prefix + key}, args...)
	fmt.Fprintf(&b, "*%d\r\n", len(parts))
	for _, v := range parts {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(v), v)
	}
	_, err = io.WriteString(c, b.String())
	must(err)
	rd := bufio.NewReader(c)
	ln, err := rd.ReadSlice('\n')
	must(err)
	check(len(ln) >= 3 && bytes.HasSuffix(ln, []byte("\r\n")), "RESP response")
	s := string(ln[1 : len(ln)-2])
	switch ln[0] {
	case '+', ':':
		return s
	case '$':
		n, e := strconv.Atoi(s)
		must(e)
		check(n > 0 && n <= 16384, "missing or oversized fixture value")
		data := make([]byte, n+2)
		_, e = io.ReadFull(rd, data)
		must(e)
		check(string(data[n:]) == "\r\n", "RESP end")
		return string(data[:n])
	default:
		panic("Redis rejected fixture command " + op)
	}
}
func (r redis) write(key string, v any) {
	data, e := json.Marshal(v)
	must(e)
	check(r.command("SETEX", key, "30", string(data)) == "OK", "JSON save")
}
func (r redis) load(key string, v any) {
	raw := r.command("GET", key)
	check(json.Valid([]byte(raw)), "expected JSON")
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	must(d.Decode(v))
}
func php(arg string) json.RawMessage {
	c := exec.Command(os.Getenv("HYPERF_PHP_HOME")+"/bin/php", "-d", "swoole.use_shortname=Off", "-d", "display_errors=stderr", "probe.php", arg)
	c.Stderr = os.Stderr
	raw, err := c.Output()
	must(err)
	check(json.Valid(raw), "PHP fixture response")
	return raw
}

type projection struct {
	Version int     `json:"v"`
	UID     string  `json:"uid"`
	Title   string  `json:"title"`
	Count   int     `json:"count"`
	Paid    bool    `json:"paid"`
	Note    *string `json:"note"`
	Notice  *string `json:"notice,omitempty"`
}

// Two readers and ordered whole-document writes reproduce the same
// read/modify/write issue independently with plain JSON.
func overlap(r redis, last string) M {
	key := "go:overlap"
	r.write(key, M{"base": "seed"})
	order := []string{"left", "right"}
	if last == "left" {
		order[0], order[1] = order[1], order[0]
	}
	ready := make(chan struct{}, 2)
	done := make(chan string, 2)
	gates := map[string]chan struct{}{"left": make(chan struct{}), "right": make(chan struct{})}
	for side, gate := range gates {
		go func() {
			var m M
			r.load(key, &m)
			check(len(m) == 1 && m["base"] == "seed", "snapshot")
			m[side] = true
			ready <- struct{}{}
			<-gate
			r.write(key, m)
			done <- side
		}()
	}
	<-ready
	<-ready
	for _, s := range order {
		close(gates[s])
		check(<-done == s, "save ordering")
	}
	var final M
	r.load(key, &final)
	check(len(final) == 2 && final["base"] == "seed" && final[last] == true, "last writer")
	return M{"save_order": order, "final": final}
}
func main() {
	var token [12]byte
	_, e := rand.Read(token[:])
	must(e)
	ns := hex.EncodeToString(token[:])
	must(os.Setenv("M3_SESSION_RUN", ns))
	port := os.Getenv("M3_REDIS_PORT")
	if port == "" {
		port = "16379"
	}
	p, e := strconv.Atoi(port)
	must(e)
	check(p > 0 && p < 65536, "port")
	r := redis{fmt.Sprintf("127.0.0.1:%d", p), "m3:sessioncheck:" + ns + ":"}
	native := strings.Repeat("A", 40)
	quick := strings.Repeat("D", 40)
	defer func() {
		for _, key := range []string{native, strings.Repeat("B", 40), strings.Repeat("C", 40), quick, "php:json", "go:reply", "go:overlap", "go:flash"} {
			r.command("DEL", key)
		}
	}()
	ran := php("write")
	var phpTrace M
	must(json.Unmarshal(ran, &phpTrace))
	raw := r.command("GET", native)
	check(strings.HasPrefix(raw, "a:") && !json.Valid([]byte(raw)), "expected PHP serialized array")
	pttl, e := strconv.Atoi(r.command("PTTL", quick))
	must(e)
	check(pttl > 0 && pttl <= 1000, "short TTL")
	var v projection
	r.load("php:json", &v)
	var members M
	r.load("php:json", &members)
	check(len(members) == 7 && v.Version == 1 && v.UID == "9007199254740993" && v.Title == "深圳" && v.Count == 0 && !v.Paid && v.Note == nil && v.Notice != nil && *v.Notice == "ok", "versioned projection")
	flash := age(r, phpTrace)
	in := v
	v.Notice = nil // one-shot field in this explicit, versioned projection
	v.Count++
	r.write("go:reply", v)
	replied := php("verify")
	writers := []M{overlap(r, "right"), overlap(r, "left")}
	time.Sleep(time.Duration(pttl+110) * time.Millisecond)
	expired := r.command("PTTL", quick)
	check(expired == "-2", "native TTL expiry")
	report := M{"php": ran, "go_flash": flash, "go": runtime.Version(), "native": M{"prefix": "a:", "bytes": len(raw), "json_valid": false, "ttl_before_ms": pttl, "ttl_after_ms": -2},
		"projection": M{"go_read_php": in, "php_read_go": replied}, "go_overlap": writers, "passed": true}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	must(enc.Encode(report))
}
