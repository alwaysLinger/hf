//go:build ignore

package gorules

import "github.com/quasilyte/go-ruleguard/dsl"

func Contracts(m dsl.Matcher) {
	m.Import("gorm.io/gorm")
	m.Match(`$base.Transaction(func($tx *gorm.DB) error { $*body })`).
		Where(m["body"].Contains(`$base.$_($*_)`)).
		Report("G0RG use the transactional handle inside this callback")
}
