// Package fixture demonstrates a known missed interception across an interface.
package fixture

type Store struct{}
type Request struct{ Audit, Executions int }
type Service interface {
	Submit(*Request) int
	Retry(*Request) int
}
type Core struct{}

//hf:provider
func NewCore(st *Store) *Core { return &Core{} }

//hf:around Audit
func (c *Core) Submit(r *Request) int {
	r.Executions++
	return 7
}

func Audit(r *Request, next func(*Request) int) int {
	r.Audit++
	return next(r)
}

// Retry is unannotated. The original receiver is passed as an interface.
func (c *Core) Retry(r *Request) int { return dispatch(c, r) }

func dispatch(s Service, r *Request) int { return s.Submit(r) }
