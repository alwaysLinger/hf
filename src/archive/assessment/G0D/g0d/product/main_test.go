package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func probe(t *testing.T, left, right string, args ...string) (int, result, string) {
	t.Helper()
	d := t.TempDir()
	for i, x := range []string{left, right} {
		path := filepath.Join(d, fmt.Sprint(i)+".json")
		if err := os.WriteFile(path, []byte(x), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	var b bytes.Buffer
	status := execute(args, &b)
	var r result
	if err := json.Unmarshal(b.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if status < 0 || status > 2 || r.Outcome != []string{"pass", "different", "invalid"}[status] || (status == 0) != (r.Count == 0) {
		t.Fatalf("unexpected result %d %s", status, b.String())
	}
	return status, r, b.String()
}
func TestCorpus(t *testing.T) {
	var cases []struct {
		Name, Mode  string
		Left, Right json.RawMessage
		Want        int
	}
	raw, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 48 {
		t.Fatal(len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			args := []string{c.Mode}
			if c.Mode != "http" {
				args = append(args, "--key", "tenant,id")
			}
			code, _, dump := probe(t, string(c.Left), string(c.Right), args...)
			if code != c.Want {
				t.Fatalf("wanted %d, got %d %s", c.Want, code, dump)
			}
		})
	}
}

func TestNoBody(t *testing.T) {
	for _, c := range []struct {
		method string
		code   int
	}{{"HEAD", 200}, {"GET", 100}, {"GET", 204}, {"GET", 205}, {"GET", 304}} {
		for _, s := range []string{"", "{}"} {
			body := fmt.Sprintf(`[{"case":"c","method":"%s","path":"/x","body":"","status":%d,"content_type":"application/json","raw":"%s"}]`, c.method, c.code, s)
			got, _, _ := probe(t, body, body, "http")
			if (s == "" && got != 0) || (s != "" && got != 2) {
				t.Fatal(body, got)
			}
		}
	}
}
func TestInvalidInputs(t *testing.T) {
	for _, s := range []string{`[{"id":"1","nested":{"a":1,"\u0061":2}}]`, `[{"id":"\ud800"}]`, `[{"id":"\udc00"}]`, `[{"id":"a"}][]`, "null", "", "[0]", string([]byte{0xff}), strings.Repeat("[", 70) + strings.Repeat("]", 70)} {
		if n, _, _ := probe(t, s, s, "rows", "--key", "id"); n != 2 {
			t.Fatal("accepted", s)
		}
	}
	x := `[{"id":"\ud83d\ude00","x":"\\ud800"}]`
	y := `[{"id":"😀","x":"\\ud800"}]`
	if n, _, _ := probe(t, x, y, "rows", "--key", "id"); n != 0 {
		t.Fatal("valid surrogate pair rejected")
	}
	if n, _, _ := probe(t, x, y, "rows", "--key", "tenant", "--key", "id"); n != 2 {
		t.Fatal("repeated option")
	}
	for _, path := range []string{"a b", "/a b", "/a#b", "/%ZZ"} {
		raw := fmt.Sprintf(`[{"case":"c","method":"GET","path":"%s","body":"","status":200,"content_type":"","raw":""}]`, path)
		if n, _, _ := probe(t, raw, raw, "http"); n != 2 {
			t.Fatal("accepted", path)
		}
	}
}
func TestDrainStates(t *testing.T) {
	for _, old := range []bool{false, true} {
		for _, done := range []bool{false, true} {
			for _, tries := range []int{0, 1, 5} {
				for _, count := range []int{0, 1, 2} {
					a := fmt.Sprintf(`[{"k":"q","done":%t}]`, old)
					b := fmt.Sprintf(`[{"k":"q","done":%t,"attempts":%d,"receipts":%d}]`, done, tries, count)
					got, _, _ := probe(t, a, b, "drain", "--key", "k")
					expected := 1
					if done && count == 1 && (old == (tries == 0)) {
						expected = 0
					}
					if got != expected {
						t.Fatal(a, b, got)
					}
				}
			}
		}
	}
}
func TestDrainInvalidFields(t *testing.T) {
	for _, name := range []string{"done", "attempts", "receipts"} {
		vals := []string{"null", "{}", "[]", "1.2", `"false"`, `""`, "-1", "9223372036854775808", "true"}
		if name == "done" {
			vals[8] = "0"
		}
		for _, v := range vals {
			a := `[{"k":"q","done":false}]`
			raw := map[string]json.RawMessage{"done": []byte("true"), "attempts": []byte("1"), "receipts": []byte("1"), "k": []byte(`"q"`)}
			raw[name] = []byte(v)
			b, e := json.Marshal([]any{raw})
			if e != nil {
				t.Fatal(e)
			}
			if n, _, _ := probe(t, a, string(b), "drain", "--key", "k"); n != 2 {
				t.Fatal(name, v, n)
			}
		}
	}
}
func TestPrivacyAndPath(t *testing.T) {
	a := `[{"id":"secret-value","a/b~x":{"customer":10}}]`
	b := strings.Replace(a, "10", "11", 1)
	n, _, s := probe(t, a, b, "rows", "--key", "id")
	if n != 1 || strings.Contains(s, "secret") || strings.Contains(s, "customer") {
		t.Fatal(s)
	}
	_, r, s := probe(t, a, b, "rows", "--key", "id", "--paths")
	if r.Items[0].Pointer != "/a~1b~0x/customer" || strings.Contains(s, "secret") {
		t.Fatal(s)
	}
}
func TestLimit(t *testing.T) {
	data := []object{}
	for i := range 130 {
		data = append(data, object{"i": fmt.Sprint(i)})
	}
	x, _ := json.Marshal(data)
	n, r, _ := probe(t, string(x), "[]", "rows", "--key", "i")
	if n != 1 || r.Count != 130 || len(r.Items) != 100 {
		t.Fatal(r)
	}
}
func FuzzParse(f *testing.F) {
	for _, seed := range []string{`[1,2]`, `[{"i":"\ud83d\ude00"}]`, `{"k":1,"k":0}`, `"\ud800"`, "null", "true", `{"1":1.0}`} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		x, e := parse([]byte(s))
		if e != nil {
			return
		}
		b, err := json.Marshal(x)
		if err != nil {
			t.Fatal(err)
		}
		y, e := parse(b)
		if e != nil {
			t.Fatal("invalid result")
		}
		if p, d := difference(x, y, true); d {
			t.Fatal("changed", p)
		}
	})
}
