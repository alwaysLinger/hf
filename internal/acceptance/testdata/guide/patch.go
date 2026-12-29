package app

import (
	"net/http"

	"github.com/hyperf/hf/validation"
	"github.com/hyperf/hf/web"
)

type EditProduct struct {
	Enabled web.Optional[bool]    `bind:"json,enabled,optional" json:"enabled"`
	Quota   web.Optional[int64]   `bind:"json,quota,optional" json:"quota"`
	Remark  web.Optional[*string] `bind:"json,remark,optional" json:"remark"`
}

//hyperf:route PATCH /products/preview
func PreviewEdit(r *http.Request) (web.Response, error) {
	input, err := web.Bind(r, 4096, validation.FormRequest[EditProduct]{
		Authorize: validation.Allow,
		Fields: []validation.Field{
			{Path: "remark", Nullable: true, Rules: []validation.Rule{
				validation.String(), validation.Length(0, 500),
			}},
		},
	})
	if err != nil {
		return web.Response{}, err
	}
	changes := make(map[string]any)
	if v, ok := input.Enabled.Get(); ok {
		changes["enabled"] = v
	}
	if v, ok := input.Quota.Get(); ok {
		changes["quota"] = v
	}
	if v, ok := input.Remark.Get(); ok {
		changes["remark"] = v
	}
	return web.JSON(http.StatusOK, changes)
}
