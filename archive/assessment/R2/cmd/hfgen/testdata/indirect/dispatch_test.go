package fixture

import "testing"

func TestIndirect(t *testing.T) {
	svc := Generated(&Store{})
	for _, c := range []struct {
		name     string
		invoke   func(*Request) int
		expected int
	}{
		{"wrapped.Submit", svc.Submit, 1},
		{"dispatch(wrapped)", func(r *Request) int { return dispatch(svc, r) }, 1},
		{"wrapped.Retry -> dispatch(raw)", svc.Retry, 0},
	} {
		r := new(Request)
		ret := c.invoke(r)
		t.Logf("%s: result=%d executions=%d audit=%d", c.name, ret, r.Executions, r.Audit)
		if ret != 7 || r.Executions != 1 || r.Audit != c.expected {
			t.Fatalf("observed behavior changed for %s; revisit boundary", c.name)
		}
	}
}
