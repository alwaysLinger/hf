package constants

import "testing"

func TestStableCodeAndUnknown(t *testing.T) {
	type Status int
	const Paid Status = 20
	src := map[Status]string{Paid: "order.paid"}
	codes := New(src, "order.unknown")
	delete(src, Paid)
	if codes.Key(20) != "order.paid" || codes.Key(9) != "order.unknown" {
		t.Fatal("metadata was not snapshotted")
	}
	if _, ok := codes.Lookup(9); ok {
		t.Fatal("unknown code reported as known")
	}
	if New(map[string]string{"A": "ok"}, "").Key("a") != "" {
		t.Fatal("string code folded")
	}
}
