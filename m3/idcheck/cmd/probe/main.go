package main

import (
	"encoding/json"
	"fmt"
	"os"

	id "example.org/hyperf-go/idcheck"
)

type vector struct {
	Name string `json:"name"`
	id.Meta
}
type row struct {
	ID      string  `json:"id"`
	Decoded id.Meta `json:"decoded"`
}
type output struct {
	Layout      []int          `json:"layout"`
	Epoch       int64          `json:"default_epoch"`
	Vectors     map[string]row `json:"vectors"`
	Transitions map[string]any `json:"transitions"`
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func read(path string, v any) {
	raw, err := os.ReadFile(path)
	must(err)
	must(json.Unmarshal(raw, v))
}
func main() {
	if len(os.Args) != 2 {
		panic("pass the PHP output as a file")
	}
	var peer output
	read(os.Args[1], &peer)
	var cases []vector
	read("cases.json", &cases)
	result := output{[]int{41, 5, 5, 12}, id.EpochMS, map[string]row{}, map[string]any{}}
	for _, v := range cases {
		wire, err := id.Encode(v.Meta)
		must(err)
		incoming := peer.Vectors[v.Name].ID
		m, err := id.Decode(incoming, v.Epoch)
		must(err)
		if wire != incoming || m != v.Meta {
			panic(fmt.Sprintf("mismatch: %s", v.Name))
		}
		result.Vectors[v.Name] = row{wire, m}
	}
	t := result.Transitions
	e := id.EpochMS
	g := id.New(e, e+100, 7, 19)
	emit := func(now int64, subsequent ...int64) []any {
		wire, err := g.Next(now, subsequent...)
		must(err)
		m, err := id.Decode(wire, e)
		must(err)
		return []any{m.MS, m.Seq, wire}
	}
	t["initial_same"] = emit(e + 100)
	t["new_ms"] = emit(e + 101)
	for i := int64(1); i <= 4094; i++ {
		r := emit(e + 101)
		if r[1] != i {
			panic("incorrect sequence")
		}
		t["last_auto"] = r
	}
	t["rollover"] = emit(e+101, e+101, e+102)
	if _, err := g.Next(e + 100); err != id.ErrBackward {
		panic("clock reversal accepted")
	}
	t["rollback"] = "rejected"
	t["recovered"] = emit(e + 103)
	if _, err := id.New(e, e-1, 7, 19).Next(e - 1); err != id.ErrRange {
		panic("invalid epoch accepted")
	}
	t["pre_epoch"] = "rejected"
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	must(enc.Encode(result))
}
