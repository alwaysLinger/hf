package main

import "reflect"

// Only top-level fields and one-shot messages are modelled here. Persist
// metadata on a separate JSON key, never on Hyperf's native session key.
type state struct {
	Values M        `json:"values"`
	Old    []string `json:"old"`
	New    []string `json:"new"`
}

func (s *state) flash(key string, value any) {
	s.Values[key] = value
	old := s.Old[:0]
	for _, k := range s.Old {
		if k != key {
			old = append(old, k)
		}
	}
	s.Old = old
	s.New = append(s.New, key)
}

func (s *state) now(key string, value any) {
	s.Values[key] = value
	s.Old = append(s.Old, key)
}

func (s *state) save(r redis) {
	for _, k := range s.Old {
		delete(s.Values, k)
	}
	s.Old = s.New
	s.New = []string{}
	r.write("go:flash", s)
}

func snapshot(s *state) M {
	m := M{}
	for k, v := range s.Values {
		m[k] = v
	}
	return m
}

func age(r redis, phpTrace M) M {
	current := state{Values: M{"uid": "9007199254740993", "paid": false, "title": "深圳", "note": nil, "count": float64(0)}}
	current.flash("notice", "ok")
	current.now("once", "current")
	out := M{"current": snapshot(&current)}
	current.save(r)
	var next state
	r.load("go:flash", &next)
	out["next"] = snapshot(&next)
	next.save(r)
	var third state
	r.load("go:flash", &third)
	out["third"] = snapshot(&third)
	for k, v := range out {
		check(reflect.DeepEqual(v, phpTrace[k]), "field mismatch at "+k)
	}
	return out
}
