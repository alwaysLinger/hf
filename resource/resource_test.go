package resource

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"testing"
)

func TestProjectionAndConditionalFields(t *testing.T) {
	type model struct {
		Secret  string
		Visible bool
	}
	type public struct {
		Count *int `json:"count,omitempty"`
	}
	calls := 0
	project := func(m model) public { return public{When(m.Visible, func() int { calls++; return 0 })} }
	rows := []model{{"private", false}, {"hidden", true}}
	a := One(rows[0], project)
	a.Meta = map[string]any{"ok": true}
	b := Collection(rows, project)
	c := Collection([]model(nil), project)
	for _, tc := range []struct {
		in   any
		want string
	}{
		{a, `{"data":{},"meta":{"ok":true}}`},
		{b, `{"data":[{},{"count":0}]}`},
		{c, `{"data":[]}`},
	} {
		buf, err := json.Marshal(tc.in)
		if err != nil || string(buf) != tc.want {
			t.Fatal(string(buf), err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestPagination(t *testing.T) {
	for _, tc := range []struct {
		rows                    []int
		page, size, total, last int
	}{
		{nil, 1, 20, 0, 1}, {[]int{1, 2}, 1, 2, 5, 3}, {[]int{3, 4}, 2, 2, 5, 3}, {[]int{5}, 3, 2, 5, 3},
		{[]int{2}, 2, math.MaxInt - 1, math.MaxInt, 2}, {[]int{1}, math.MaxInt, 1, math.MaxInt, math.MaxInt},
	} {
		p, err := Paginate(tc.rows, tc.page, tc.size, tc.total, strconv.Itoa)
		if err != nil || p.Meta.LastPage != tc.last || p.Data == nil {
			t.Fatal(p, err)
		}
		q := p.WithLinks(strconv.Itoa)
		if p.Links != nil || q.Links.First != "1" || q.Links.Last != strconv.Itoa(tc.last) || q.WithLinks(nil).Links != nil {
			t.Fatal(p, q)
		}
		if tc.page > 1 {
			if q.Links.Prev == nil || *q.Links.Prev != strconv.Itoa(tc.page-1) {
				t.Fatal(q)
			}
		} else if q.Links.Prev != nil {
			t.Fatal(q)
		}
		if tc.page < tc.last {
			if q.Links.Next == nil || *q.Links.Next != strconv.Itoa(tc.page+1) {
				t.Fatal(q)
			}
		} else if q.Links.Next != nil {
			t.Fatal(q)
		}
	}
}

func TestInvalidPageNeverProjects(t *testing.T) {
	for _, tc := range [][3]int{{0, 1, 1}, {1, 0, 1}, {1, 1, -1}, {3, 1, 2}, {1, 2, 2}, {math.MaxInt, math.MaxInt, math.MaxInt}, {1, 1, 0}} {
		_, err := Paginate([]int{1}, tc[0], tc[1], tc[2], func(int) int { t.Fatal("projected"); return 0 })
		if !errors.Is(err, ErrPage) {
			t.Fatal(tc, err)
		}
	}
}
