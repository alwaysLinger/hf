//go:build ignore

package gorules

import "github.com/quasilyte/go-ruleguard/dsl"

func Protected(m dsl.Matcher) {
	m.Import("example.com/lintlab/fixture")
	m.Match(`$f($x, $*_)`).Where(m["x"].Type.Is(`*fixture.Core`)).Report("HF003 raw first argument")
	m.Match(`$x.Submit`).Where(m["x"].Type.Is(`*fixture.Core`)).Report("HF004 selected Submit")
	m.Match(`var $v Service = $x`).Where(m["x"].Type.Is(`*fixture.Core`)).Report("HF005 storing raw implementation in Service")
}
