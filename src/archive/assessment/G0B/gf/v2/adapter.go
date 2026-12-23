package adapter

import (
	core "g0b.local/common"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/util/guid"
)

func New(store core.Store, observer core.Observer) core.App {
	svc := core.NewService(store, observer)
	s := ghttp.GetServer(guid.S())
	s.BindHandler("POST:/v1/leads", ghttp.WrapF(core.HTTP(svc.Submit)))
	s.BindHandler("POST:/v1/leads/retry", ghttp.WrapF(core.HTTP(svc.Retry)))
	s.SetAddr("127.0.0.1:0")
	s.SetDumpRouterMap(false)
	if err := s.Start(); err != nil {
		panic(err)
	}
	return core.App{HTTP: s, Consume: svc.Submit}
}
