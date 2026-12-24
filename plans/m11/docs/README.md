# M11 · Web 应用迁移

[双版本验收](../README.md) · [108 组件进度](../Hyperf_Go_M11_108组件迁移进度.csv) · [HTTP 基础](../../history/components/web/README.md) · [示例源码](../../../src/cmd/hf/api.go.tmpl)

已有项目可以继续使用 `//hyperf:route`、`web.Group` 和 `web.BindJSON`。要把带凭据的接口加到同一个应用，在容器注册 `*web.Router`，按路由指定中间件。可以直接运行 `make web` 查看并复测下列流程。

## 生成一个带访问控制的 API

在仓库根目录使用 Bash。示例在本机回环地址运行，临时凭据只供本次演练。应用里原有的 `/healthz` 与订单示例保留原行为，访问控制只覆盖 `/desk/v1` 路由组。

~~~bash
work=$(mktemp -d)
GOWORK=off go build -o "$work/hf" ./src/cmd/hf
cd "$work"
export GOWORK=off
./hf new app example.org/notebook
./hf make api desk app
./hf check app
(cd app && go build -o ../notebook .)
export HF_API_READER=$(python3 -c 'import secrets; print(secrets.token_hex(32))')
export HF_API_WRITER=$(python3 -c 'import secrets; print(secrets.token_hex(32))')
HF_HTTP_ADDR=127.0.0.1:18081 HF_ORDER_DIR="$work/data" ./notebook serve &
pid=$!
~~~

看到 `LISTEN` 后在同一个终端执行。依次预期返回 201、200、403、200。最后一个请求返回文件类型、字节数和换行数。

~~~bash
api=http://127.0.0.1:18081/desk/v1
curl -i -X PUT -H "Authorization: Bearer $HF_API_WRITER" \
  -H 'Content-Type: application/json' --data '{"title":"深圳"}' "$api/notes/7"
curl -i -H "Authorization: Bearer $HF_API_READER" "$api/notes/7?compact=true"
curl -i -X PATCH -H "Authorization: Bearer $HF_API_READER" \
  --data-urlencode 'title=高州' "$api/notes/7"
printf '深圳\nGo\n' > note.txt
curl -i -H "Authorization: Bearer $HF_API_WRITER" -F file=@note.txt "$api/inspect"
kill -TERM "$pid"
wait "$pid"
unset HF_API_READER HF_API_WRITER
~~~

两个令牌都未设置时，受保护的请求返回 401。设置后必须为两个不同的 64 位十六进制字符串，缺一个或两个相同都会启动失败。示例把 0–255 号笔记存在进程内，两个主体共享笔记，重启后清空。GET 和回退到 GET 的 HEAD 按主体共用配额，初始 2 个令牌，每 30 秒补充 1 个。写入和上传只允许写用户。示例使用演练凭据，上线前应接入业务身份服务、资源归属校验、持久层及 TLS。

## 从 M10 离线应用升级

先升级应用依赖，再生成新接口。只替换 `hf` 可执行文件时，旧项目仍引用原来的 `framework/`，生成命令会报 `undefined: web.Router`。实测旧项目拒绝本次生成，模块目录回退，原装配清单保持不变。

1. 保留旧版工具和项目快照。对照 `go.mod` 确认使用本地 `replace` 还是[模块依赖](../../m7/docs/release.md)。
2. 对于未定制的离线运行时，用新版 `hf new` 生成临时项目，审查差异后更新应用内的 `framework/`。保留业务模块、配置和项目自己的 `go.mod`。如有运行时本地改动，先合并这些差异。
3. 在项目根目录执行 `hf make api desk`、`hf check .` 和 `go test -race ./...`。已有 Router 提供者的项目应合并路由声明，避免重复注册。
4. 回退时一并恢复业务代码、依赖与旧运行时，再用旧工具执行 `hf generate .`，核对清单并运行测试。只回退运行时会留下依赖新 API 的代码。

## 从 Hyperf 接入现有应用

| 应用需求 | Go 入口 | 迁移时注意 |
| --- | --- | --- |
| A · 分组路由、中间件和反向生成 URL | [NewRouter / NamedGroup](../../../src/web/router.go) | 启动时复制路由表。拒绝同一方法下可能匹配相同地址的命名路由 |
| B · 读取并验证参数 | [Bind 与 FormRequest](binding.md) | 路径、查询、JSON、表单按字段选来源。重复标量和未知参数返回 400 |
| C · 上传 | [Upload / Uploads](upload.md) | 分别限制总量、文件、字段和数量。文件仅在本次调用内可用 |
| D · 认证、授权和限流 | [Bearer / RequireScopes / RateLimit](access.md) | 应用解析身份，权限逐项匹配，配额只在单个进程内共享 |
| E · 异常响应 | [ExceptionChain](../../../src/web/json.go) 与 [WithErrorHeaders](../../../src/web/error_headers.go) | 业务专用映射排在 JSON 兜底之前，保留挑战、可用方法和重试时间 |
| F · 生成与安装 | [hf make api](../../../src/cmd/hf/project.go) | 在 `modules/名称/entry.go` 生成可编辑模块，经现有编译器装配。安装失败时检查原清单 |

### 注册和调用顺序

以下示例可用于已有模块。`show` 是业务处理器，`auth` 是应用提供的验证函数。若已有 `*web.Router`，把多个模块的 `[]web.NamedRoute` 汇总后只注册一次。无需同时为这些路由声明 `//hyperf:route`。

~~~go
//hyperf:provide
func Routes() (*web.Router, error) {
    routes := web.NamedGroup("/v1", []web.Middleware{web.Bearer(auth)},
        web.NamedRoute{Name: "orders.show", Route: web.Route{
            Method: "GET", Pattern: "/orders/{id}", Handle: show,
            Middleware: []web.Middleware{web.RequireScopes("orders:read")},
        }},
    )
    return web.NewRouter(nil, routes...)
}
~~~

- [kernel](../../../src/kernel/app.go) 在 Boot 完成后、启动监听前把命名路由与生成路由合并。直接使用 `net/http` 时先调用 `opts, err := router.Mount(opts)`，检查错误后交给 `web.NewServer(opts)`。
- 原有全局中间件在最外层，接着是 Router 全局、各层分组和端点中间件。返回时逆序退出。404 和 405 经过全局链。按现有约定，JSON 预解析早于路由和认证，格式错误或超限可先返回 400 或 413。上传在端点中间件中读取，可放在鉴权之后。
- `router.URL("orders.show", map[string]string{"id": "A 7"}, nil)` 返回 `/v1/orders/A%207`。传原始值，只编码一次。参数缺失、多余、为空、包含路径分隔符或为点段均返回错误。命名路由的静态段只用 ASCII 字母、数字和 `-._~`，不支持正则占位符和可选段。旧路由保留已有的静态优先策略。
- `NewServer` 默认把授权拒绝与字段校验错误映射为 403 与 422 的纯文本。`hf new` 模板已有 JSON 异常链，字段错误放在 `errors`，异常详情不回显。`WithErrorHeaders` 仅在匹配的状态上传递 `WWW-Authenticate`、`Allow` 或 `Retry-After`，不能借此设置 Cookie 或透传任意请求头。

## 参考与范围

对照 [Hyperf 在线文档](https://hyperf.wiki/3.2/)、v3.2.9 的[路由](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/router.md)、[中间件](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/middleware/middleware.md)、[异常](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/exception-handler.md)、[RouteCollector](https://github.com/hyperf/hyperf/blob/v3.2.9/src/http-server/src/Router/RouteCollector.php) 与 [MiddlewareManager](https://github.com/hyperf/hyperf/blob/v3.2.9/src/http-server/src/MiddlewareManager.php)。PHP 实测覆盖路由表、请求和上传对象。Go 使用同步处理器和显式中间件顺序，未移植 PSR-15 容器解析、注解优先级或自动去重。
