// Deliberately invalid for hfgen. The package compiles as ordinary Go.
package fixture

type Store struct{}
type Service interface{ Submit(int) int }
type Core struct{}

//hf:provider
func NewCore(st *Store) *Core { return &Core{} }

//hf:around Audit
func (s *Core) Submit(n int) int          { return n + 1 }
func Audit(n int, next func(int) int) int { return next(n) }
func Bypass(st *Store) Service            { return NewCore(st) }
