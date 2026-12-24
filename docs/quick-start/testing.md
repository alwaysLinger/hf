# 应用测试

[开发手册](../README.md) · [创建第一个服务](overview.md) · [生命周期](../core/lifecycle.md)

下面的测试使用快速入门中的 `example.org/hello` 模块和 `greeting` 服务，不需要占用 TCP 端口。若你的模块名不同，请把导入路径改成自己 `go.mod` 中的模块名。

## 从两个入口验证同一个服务

在应用根目录新建 `greeting_test.go`。

~~~go
package main

import (
    "encoding/json"
    "net/http"
    "net/http/httptest"
    "strings"
    "testing"

    "example.org/hello/wired"
)

func TestGreeting(t *testing.T) {
    t.Setenv("HF_CFG__SERVICES__GREETING__PREFIX", "shop")
    app, err := wired.Build()
    if err != nil {
        t.Fatal(err)
    }
    t.Cleanup(func() {
        if err := app.Close(); err != nil {
            t.Error(err)
        }
    })

    got, err := app.Call(t.Context(), "service:greeting", "Lin")
    if err != nil || got != "command:shop:Lin" {
        t.Fatalf("command = %q, error = %v", got, err)
    }

    for _, tc := range []struct {
        body string
        code int
    }{
        {`{"text":"Lin"}`, http.StatusOK},
        {`{"text":" "}`, http.StatusUnprocessableEntity},
    } {
        req := httptest.NewRequest(http.MethodPost, "/services/greeting", strings.NewReader(tc.body))
        req.Header.Set("Content-Type", "application/json")
        rec := httptest.NewRecorder()
        app.HTTP.ServeHTTP(rec, req)
        if rec.Code != tc.code {
            t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
        }
        if tc.code == http.StatusOK {
            var result struct{ Value string }
            if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result.Value != "http:shop:Lin" {
                t.Fatalf("response = %s, error = %v", rec.Body, err)
            }
        }
    }
}
~~~

~~~sh
hf check .
go test -run '^TestGreeting$' -v .
go test -race -count=1 ./...
~~~

使用 `-race` 时需要当前平台支持 Go 的竞态检测器，以及可用的 C 编译器。`t.Setenv` 修改进程环境，请勿在这个测试内调用 `t.Parallel()`。

## 选择测试边界

- 只验证业务算法时，直接调用普通 Go 函数或提供接口的测试实现，便于精确控制输入与失败条件。
- 要测试依赖注入、路由、配置和切面时，像上例一样通过 `wired.Build` 创建完整应用。使用 `app.Call` 和 `app.HTTP` 进入真实调用作用域。
- 要验证监听地址、信号停机或客户端断开时，启动独立进程并使用回环地址。内存响应记录器不会模拟真实套接字。
- 为每个拥有资源的应用安排清理。并发调用结束之前，不要从测试代码直接关闭容器或连接池。
