# Go HTTP 适配层

[Web 应用示例](../../../m11/docs/README.md) · [按来源绑定](../../../m11/docs/binding.md) · [文件上传](../../../m11/docs/upload.md) · [认证、授权和限流](../../../m11/docs/access.md)

`web.New` 保留 M1 的路由注册方式和原始请求体处理方式。需要分组、严格检查静态路由被遮蔽、自动解析 JSON 或处理取消时，可用 `web.NewServer(web.Options{...})`。两者都返回实现了 `http.Handler` 的 `*web.App`。完整可执行样例在 [requestlab/cmd/server](../../../../src/archive/m2/requestlab/cmd/server/main.go)。

~~~go
func buildAPI() (*web.App, error) {
    show := func(r *http.Request) (web.Response, error) {
        v, present := web.Inputs(r).Get("profile.age")
        if !present {
            return web.Text(422, "missing age"), nil
        }
        if v == nil {
            return web.Text(422, "null age"), nil
        }
        return web.Text(200, fmt.Sprint(r.PathValue("id"), " ", v)), nil
    }
    routes := web.Group("/api/v1", nil,
        web.Route{Method: "POST", Pattern: "/users/{id}", Handle: show},
    )
    return web.NewServer(web.Options{
        Events: event.New(), Routes: routes, MaxJSONBytes: 64 << 10,
    })
}
~~~

示例使用 `fmt`、`net/http`、`github.com/huangdijia/hyperf-go/src/event` 和 `github.com/huangdijia/hyperf-go/src/web`。`MaxJSONBytes` 须显式设置正值。示例采用 64 KiB，属于调用方策略。

## 路由和执行顺序

- `Group(prefix, middleware, routes...)` 按调用顺序展开路由，复制切片，直接拼接前缀。嵌套时把内组结果作为外组的可变参数。不会修正双斜杠或尾斜杠。
- `NewServer` 将注册方法转成大写。支持普通静态段和独占整段的 `{id}`，变量名以 ASCII 字母或下划线开头，后续允许数字和连字符。同一方法下，重复模板、同形变量模板、同一模板重复使用变量，以及先定义变量再定义被其遮蔽的静态路由，都会在构造时返回错误。静态先注册时可命中静态，两条部分重叠的变量路由按原顺序选第一条。M1 的 `New` 仍允许变量在前、静态在后。
- 路径按 `URL.EscapedPath()` 分段。命中后从 `Request.Pattern` 读取模板，从 `PathValue` 获取仍然转义的参数。显式 HEAD 优先于 GET 回落。405 通过 `Allow` 响应头列出方法，默认文本处理器也保留原正文。M2 依次扫描静态表与变量表，每张表按方法首次出现顺序输出，因此相同方法可以各出现一次。
- 全局中间件先进入，再按外组、内组、路由顺序进入，成功时逆序返回。404 和 405 仍经过全局中间件。中间件可短路，也可向调用方返回错误。应用启动时组装链，每个闭包都须能跨请求并发使用。
- 不支持 FastRoute 自定义正则、可选段、通配方法、注解发现、Hyperf 按类去重或优先级排序。请明确提供最终的中间件顺序。路由查找为线性扫描，构建期静态遮蔽检查最坏为平方复杂度。

## 从请求读取字段

`web.Inputs(r)` 返回请求级视图。`Query` 读取普通查询键，重复键取最后一个。`Post` 读取 JSON 字段，允许 `a.0.name` 这样的对象路径和数组下标。`Get` 先合并顶层查询键与 JSON，查询键覆盖同名 JSON 子树。三者均返回 `(value, present)`。

| 输入 | `Get("v")` 的值 | present |
| --- | --- | --- |
| `{}` | `nil` | false |
| `{"v":null}` | `nil` | true |
| `{"v":false}` | `false` | true |
| `{"v":0}` | `json.Number("0")` | true |
| `{"v":"0"}` | 字符串 `"0"` | true |
| `{"v":""}` | 空字符串 | true |
| `?v=` 与 `{"v":3}` | 空字符串，`Post("v")` 仍可读取 3 | true |

解析发生在路由分派和 `Received` 前。支持 `application/json` 与 `text/json`，忽略大小写和分号后的参数。非 JSON 请求体保持原样。空正文和合法的顶层标量均无可读取字段。成功解析后仍能从 `r.Body` 读取原始字节。请把返回的 map 或切片视为只读。语法错误和读失败进入异常处理，默认 400，超限默认 413。解析失败不派发请求事件。限制只应用于 JSON 字节，其他媒体类型及通用传输限制由调用方处理。

使用 Go 标准库解码，数值保留原始文本。未模拟 PHP 的整型溢出、浮点格式化、数组键转换、空对象转空数组及全部 JSON 解析错误文案。查询参数仅覆盖普通键，未复现 PHP 方括号嵌套、键名改写和 `data_get` 通配符。表单、文件和 XML 均不在本轮范围。

## 回调失败和取消

- `Received` 失败或处理链返回错误时，按注册顺序调用异常处理器，首个返回 `true` 的处理器决定结果。处理器自身 panic 走一次空正文 400 兜底。`NewServer` 默认把表单拒绝和校验失败映射为 403、422。未处理的普通错误默认 500，`*HTTPError` 按其状态和消息输出。
- `Handled` 在写出前派发，`Terminated` 在写出尝试后派发。M2 给每个阶段提供响应副本，监听器返回错误或 panic 时记录日志，保留原响应。两个阶段的 `Err` 指向原请求错误。响应复制有额外内存开销。采用同步缓冲写出，未实现流式传输，事件无法证明客户端已收到正文。
- 入口已取消时跳过解析与生命周期。`Received` 返回后再次检查上下文，已取消则跳过业务链，仍派发 `Handled` 与 `Terminated`。进入业务后需由处理器配合检查 `r.Context()` 并返回错误。`context.Canceled` 和 `context.DeadlineExceeded` 默认转为 408，已断开的客户端通常收不到这个状态。这里描述的是 Go 适配层策略，未用 PHP 端验证取消行为。
- [server_test.go](../../../../src/web/server_test.go) 包含客户端真实回环断开、事件阶段取消、异常回调、响应隔离、JSON 上限和路由注册测试。双端行为及已知差异见 [requestlab](../../../m2/requestlab/README.md)。
