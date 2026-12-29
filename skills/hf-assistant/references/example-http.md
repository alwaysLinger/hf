# 给已有 HTTP 服务增加带校验的接口

在[最小应用](example-project.md)根目录，先确认 `POST /preview` 尚未注册。若已有同名接口，只修改原处理器，保留原有鉴权。

```sh
hf describe routes --method POST --json
```

新建 `modules/app/preview.go`。这个公开示例仅回显标题，`validation.Allow` 允许所有调用者。业务接口应检查访问权限，校验失败立即返回。

```go
package app

import (
	"net/http"

	"github.com/hyperf/hf/validation"
	"github.com/hyperf/hf/web"
)

type previewInput struct {
	Title string `json:"title"`
}

//hyperf:route POST /preview
func Preview(r *http.Request) (web.Response, error) {
	input, err := web.BindJSON(r, 4096, validation.FormRequest[previewInput]{
		Authorize: validation.Allow,
		Fields: []validation.Field{
			{Path: "title", Rules: []validation.Rule{validation.Required()}},
		},
	})
	if err != nil {
		return web.Response{}, err
	}
	return web.JSON(http.StatusOK, input)
}
```

在应用根目录新建 `preview_test.go`。若模块名不同，按 `go.mod` 修改 `wired` 的导入路径。本例使用主线离线骨架的 `hftest` 包。旧项目可按[测试约定](hf-testing.md)使用原生 `httptest`，无需为此改动应用依赖。

```go
package main

import (
	"testing"

	"example.org/shop/wired"
	"github.com/hyperf/hf/hftest"
)

func TestPreview(t *testing.T) {
	c := hftest.New(t, wired.Build)
	for _, title := range []string{"茶杯", " "} {
		rec, err := c.JSON(t.Context(), "POST", "/preview", map[string]string{"title": title})
		if err != nil {
			t.Fatal(err)
		}
		if title == " " {
			hftest.AssertFieldError(t, rec, "title", "required")
			continue
		}
		hftest.AssertStatus(t, rec, 200)
	}
}
```

```sh
hf generate .
hf check .
hf describe routes --method POST --path /preview --json
go test -count=1 -v -run '^TestPreview$' .
```

路由表应列出 `POST /preview`。测试在进程内发请求，正常标题返回 200，空白标题返回 422，`errors.title` 包含 `required`。遇到 404 先核对[路由](hf-http.md)与生成结果，403 检查授权，415 检查请求头。若校验错误返回 500，检查应用是否注册了 `web.JSONExceptions`。详见[参数校验](hf-validation.md)。
