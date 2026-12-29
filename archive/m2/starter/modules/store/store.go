package store

import (
	"example.org/hyperf-go/config"
	"sync/atomic"
)

func ConfigProvider() map[string]any {
	return map[string]any{"shop": map[string]any{"prefix": "order"}}
}

type State struct {
	Booted atomic.Int32
	Opens  atomic.Int32
	Closes atomic.Int32
}

func NewState() *State { return &State{} }

//hyperf:boot 100
func OnBoot(s *State) error {
	s.Booted.Add(1)
	return nil
}

type Receipt struct{ Prefix, Region string }

//hyperf:provide lazy
func OpenReceipt(c *config.Repository, s *State) (*Receipt, func() error, error) {
	s.Opens.Add(1)
	return &Receipt{c.Get("shop.prefix", "").(string), c.Get("shop.region", "").(string)}, func() error { s.Closes.Add(1); return nil }, nil
}

type Format struct{}

func NewFormat() *Format                                 { return &Format{} }
func (f *Format) Label(prefix, region, id string) string { return prefix + "-" + region + "-" + id }
