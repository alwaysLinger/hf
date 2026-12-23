//go:build ignore

package gorules

import "github.com/quasilyte/go-ruleguard/dsl"

func Protected(m dsl.Matcher) {
	m.Import("example.com/lintlab/fixture")
	m.Match(`dispatch($x, $r)`).Where(m["x"].Type.Is(`*fixture.Core`)).Report("HF001 raw dispatch")
	m.Match(`$x.Submit($r)`).Where(m["x"].Type.Is(`*fixture.Core`)).Report("HF002 direct Submit")
}
