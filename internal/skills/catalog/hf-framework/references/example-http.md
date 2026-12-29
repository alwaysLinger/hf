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

在应用根目录新建 `preview_test.go`。若模块名不同，按 `go.mod` 修改 `wired` 的导入路径。

```go
package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"example.org/shop/wired"
)

func TestPreview(t *testing.T) {
	app, err := wired.Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	for body, want := range map[string]int{`{"title":"茶杯"}`: 200, `{"title":" "}`: 422} {
		req := httptest.NewRequest("POST", "/preview", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		app.HTTP.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("POST /preview returned %d, want %d", rec.Code, want)
		}
	}
}
```

```sh
hf generate .
hf check .
hf describe routes --method POST --path /preview --json
go test -count=1 -v -run '^TestPreview$' .
```

路由表应列出 `POST /preview`。测试在进程内发请求，正常标题返回 200，空白标题返回 422。遇到 404 先核对[路由](hf-http.md)与生成结果，403 检查授权，415 检查请求头。若校验错误返回 500，检查应用是否注册了 `web.JSONExceptions`。详见[参数校验](hf-validation.md)。
