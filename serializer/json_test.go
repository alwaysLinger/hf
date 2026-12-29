package serializer

import (
	"encoding/json"
	"math"
	"testing"
)

func TestTypedJSON(t *testing.T) {
	type item struct {
		ID    string
		Price any
		Note  *string
	}
	for _, body := range []string{`{"ID":"a","extra":0}`, `{"ID":"a"} {}`, `{"ID":"a"}!`, `{"ID":42}`, "", string([]byte{'"', 0xff, '"'})} {
		if v, err := Decode[item]([]byte(body)); err == nil || v.ID != "" {
			t.Fatal(body, v)
		}
	}
	raw, err := Encode(item{ID: "42", Price: json.Number("9007199254740993")})
	if err != nil {
		t.Fatal(err)
	}
	v, err := Decode[item](raw)
	if err != nil || v.Price != json.Number("9007199254740993") || v.Note != nil {
		t.Fatal(v, err)
	}
	if _, err = Encode(math.Inf(1)); err == nil {
		t.Fatal("infinite value")
	}
}
