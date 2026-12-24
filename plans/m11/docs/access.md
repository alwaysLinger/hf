# M11 · 认证、权限与按主体限流

[认证中间件](../../../src/web/access.go)接收应用提供的 `web.Authenticator`，返回的身份供后续中间件和处理器使用。[限流中间件](../../../src/web/ratelimit.go)复用 [governance.Bucket](../../../src/governance/policy.go)。两者可直接挂到路由组。

## 在启动时配置

~~~go
func privateRoutes(verify web.Authenticator, list web.Handler) ([]web.Route, error) {
    quota, err := web.RateLimit(30, time.Minute, 1024)
    if err != nil {
        return nil, err
    }
    return web.Group("/v1", []web.Middleware{
        web.Bearer(verify),
        web.RequireScopes("orders:read", "store:member"),
        quota,
    }, web.Route{Method: "GET", Pattern: "/orders", Handle: list}), nil
}
~~~

按此顺序，认证或授权失败不会消耗主体的配额。通过限流检查后即扣减一个令牌，即使业务处理失败也不回补。需要按接口隔离时分别构建限流中间件。同一实例挂到多个路由时共享配额。

- `verify(ctx context.Context, token string) (web.Principal, error)` 由应用实现，需支持并发和取消。只接收单个 `Authorization: Bearer …` 中的令牌，不从查询参数、Cookie 或表单取令牌。凭据无效返回 `web.ErrInvalidToken`，验证服务异常返回其他错误。使用 TLS，避免日志、追踪和错误详情记录原始请求头。框架不签发令牌，也不内置 JWT 验签、密钥管理或撤销策略。
- 验证成功后用 `web.Principal{Subject: userID, Scopes: scopes}` 返回身份。主体使用稳定的非秘密标识，不能为空、含首尾空白或超过 256 字节。多租户系统应确保标识跨租户唯一。不要把令牌本身作为主体。权限要求全部满足，区分大小写，不做前缀或通配匹配。
- 处理器用 `p, ok := web.PrincipalFrom(r.Context())` 取身份副本。读取数据时还需校验租户和资源归属。身份只随中间件向下游传播，原请求及外层事件监听器不自动获得身份。验证器返回的错误文本不会透传。请求头仍可能出现在请求对象中。
- `Bearer(nil)`、空的权限要求和非法权限名会在编译路由时失败。服务的 JSON 请求体预处理早于路由中间件。该配额只限制已通过认证授权的请求，入口流量与验证服务本身需独立保护。

## HTTP 行为

| 场景 | 状态 | 响应头 |
| --- | --- | --- |
| 未提供 Bearer 凭据或未带身份就执行权限、限流检查 | 401 | `WWW-Authenticate: Bearer` |
| 重复提交 Authorization | 400 | `WWW-Authenticate: Bearer error="invalid_request"` |
| Bearer 令牌格式不符、凭据无效或返回的主体不合要求 | 401 | `WWW-Authenticate: Bearer error="invalid_token"` |
| 缺少任一所需权限 | 403 | `WWW-Authenticate: Bearer error="insufficient_scope"` |
| 验证服务异常 | 503 | 无重试时间承诺 |
| 主体令牌不足 | 429 | `Retry-After`，按补充一个完整令牌的时长向上取整到秒 |
| 新主体到达时表已满，现有配额均不可回收 | 503 | `Retry-After`，按最早可回收时间向上取整到秒 |

错误交给统一异常链。上表使用默认状态映射，响应体可用 `web.JSONExceptions` 统一渲染。协议参考 [RFC 6750 §2–3](https://www.rfc-editor.org/rfc/rfc6750#section-2) 和 [RFC 6585 §4](https://www.rfc-editor.org/rfc/rfc6585#section-4)。

## 配额边界与迁移差异

示例允许每个主体初始突发 30 次，每 2 秒补充一个令牌，上限为 30。每个实例最多记录 1024 个主体。记录按最后一次成功扣减排序，满表时仅回收自上次扣减起已过一个完整周期的记录。拒绝请求不会延长该周期。重试时间只是建议，期间其他请求仍可能消耗配额。

Hyperf v3.2.9 的[限流文档](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/rate-limit.md)与 [RateLimitHandler](https://github.com/hyperf/hyperf/blob/v3.2.9/src/rate-limit/src/Handler/RateLimitHandler.php)提供按注解配置的令牌桶，存储默认使用 Redis。这里显式注册 HTTP 中间件，进程本地计数，超额立即拒绝，单次固定消费一个令牌，重启会重置。多进程、多副本不共享限额。尚未覆盖分布式存储、等待队列、注解优先级和限流回调。

## 复测

~~~bash
go test -mod=readonly -race -count=1 -run '^Test(Access|RateLimit)' ./src/web
~~~

[权限测试](../../../src/web/access_test.go)覆盖请求头、权限组合、上下文隔离与取消。[配额测试](../../../src/web/ratelimit_test.go)用 Go 虚拟时间验证补充、回收和跨路由共享。并发用例使用同一主体的两个测试令牌，80 次调用中断言放行 9 次、限流 71 次。这里的验证器由测试函数实现，未连接外部身份服务。
