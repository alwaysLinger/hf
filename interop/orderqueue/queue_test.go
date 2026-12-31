package orderqueue

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOrderWire(t *testing.T) {
	const body = `{"v":1,"type":"order.changed","event_id":"order:9007199254741003:1","order_id":"9007199254741003","tenant":"m4","version":1,"amount":"1234567890123456.7890","note":null,"delivery":"0123456789abcdef0123456789abcdef","attempts":0}`
	v, err := Decode(body)
	if err != nil || v.Order != "9007199254741003" || v.Amount != "1234567890123456.7890" || v.Note != nil {
		t.Fatal(v, err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	round, err := Decode(string(b))
	if err != nil || round != v {
		t.Fatal(round, err)
	}
	for _, p := range [][2]string{{`"v":1`, `"v":2`}, {`"v":1`, `"v":1,"extra":true`}, {`"note":null,`, ""}, {`"attempts":0`, `"attempts":null`}, {`"attempts":0`, `"attempts":3`}, {`"order_id":"9007199254741003"`, `"order_id":9007199254741003`}, {"order:9007199254741003:1", "order:9007199254741003:2"}, {"0123456789abcdef", "bad"}, {"order.changed", "unknown"}, {`"tenant":"m4"`, `"tenant":""`}, {`"amount":"1234567890123456.7890"`, `"amount":12.3`}, {"}", "}{}"}} {
		bad := strings.Replace(body, p[0], p[1], 1)
		if _, err := Decode(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
