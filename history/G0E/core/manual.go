package core

func Build(e *Env) (*App, func(), error) {
	var stack []func()
	j, c, err := OpenJournal(e)
	if err != nil {
		return nil, nil, err
	}
	stack = append(stack, c)
	s, c, err := OpenStore(j)
	if err != nil {
		Release(stack)()
		return nil, nil, err
	}
	stack = append(stack, c)
	bus := NewBus([]Listener{Index(e), Notify(e)})
	service, err := NewService(s, bus, e)
	if err != nil {
		Release(stack)()
		return nil, nil, err
	}
	return Endpoints(service, []Middleware{Audit(e), Rescue(e), Validate(e)}), Release(stack), nil
}
