package translation

import "testing"

func TestImportFallbackAndPlaceholder(t *testing.T) {
	c, err := FromJSON("en", []byte(`{"zh":{"order":{"paid":":name 已付款"}},"en":{"order.paid":":Name paid :amount for :NAME, :id2/:id"}}`))
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"name": "ada", "amount": "1", "id": "x", "id2": "y"}
	if got := c.Get("fr", "order.paid", vars); got != "Ada paid 1 for ADA, y/x" {
		t.Fatal(got)
	}
	if got := c.Get("zh_TW", "order.paid", vars); got != "ada 已付款" {
		t.Fatal(got)
	}
	if got := c.Get("es", "missing", vars); got != "missing" {
		t.Fatal(got)
	}
	for _, data := range []string{`{"en":{"a":{"b":"C"},"a.b":"D"}}`, `{"zh":{"a":1}}`, `null`} {
		if _, err := FromJSON("", []byte(data)); err == nil {
			t.Fatal(data)
		}
	}
}

func TestChoiceAndIsolation(t *testing.T) {
	lines := map[string]map[string]string{"en": {"a": "{0} empty|{1} one|[2,*] :count items", "b": "car|cars"}, "zh": {"b": "车|cars"}}
	c := New("en", lines)
	delete(lines["en"], "a")
	vars := map[string]string{"count": "99"}
	for n, want := range []string{"empty", "one", "2 items"} {
		if got := c.Choice("en", "a", n, vars); got != want {
			t.Fatal(got)
		}
	}
	if vars["count"] != "99" || c.Choice("zh-HK", "b", 2, nil) != "车" || c.Choice("fr", "b", 2, nil) != "cars" {
		t.Fatal("request isolation or plural selection failed")
	}
}
