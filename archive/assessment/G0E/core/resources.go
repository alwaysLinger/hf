package core

import "context"

//hf:provide
func OpenJournal(e *Env) (*Journal, func(), error) {
	e.Note(context.Background(), "open:journal")
	if e.Fail == "journal" {
		return nil, nil, ErrOpen
	}
	return &Journal{e}, func() { e.Note(context.Background(), "close:journal") }, nil
}

//hf:provide
func OpenStore(j *Journal) (*Store, func(), error) {
	e := j.env
	e.Note(context.Background(), "open:store")
	if e.Fail == "store" {
		return nil, nil, ErrOpen
	}
	return &Store{env: e, seen: map[string]bool{}}, func() { e.Note(context.Background(), "close:store") }, nil
}

//hf:provide
func NewBus(ls []Listener) *Bus { return &Bus{append([]Listener(nil), ls...)} }

//hf:provide
func NewService(s *Store, b *Bus, e *Env) (*Service, error) {
	e.Note(context.Background(), "open:service")
	if e.Fail == "service" {
		return nil, ErrOpen
	}
	return &Service{s, b}, nil
}

//hf:provide
func Endpoints(s *Service, m []Middleware) *App {
	submit := chain(s.action("submit"), m)
	return &App{Submit: submit, Retry: chain(s.action("retry"), m), Consume: submit}
}
