package adapter

import core "g0b.local/common"

//go:generate go run ../cmd/bindgen
var provide = core.NewService

type Routes struct {
	Submit core.Action `hf:"POST /v1/leads,consume"`
	Retry  core.Action `hf:"POST /v1/leads/retry"`
}
