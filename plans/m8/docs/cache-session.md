# M8-D · 缓存、租约与会话

[缓存实现](../../../src/cache) · [会话实现](../../../src/session) · [M3 跨语言会话复测](../../m3/sessioncheck/README.md)

两个包共用调用方提供的同步 `go-redis/v9` 客户端。建议由容器管理连接池，只在请求排空后释放。`Store` 和 `Manager` 可以共享，每个请求单独加载一份 `Session`。主模块提供这两个包，离线脚手架的标准库子集未内嵌 Redis 驱动。

## 缓存

命名空间使用 1 到 64 个英文字母、数字、下划线或连字符。不同应用和环境应使用不同命名空间。键必须非空。缓存值为字节串，调用方自行确定序列化格式。检查 `Get` 的三项返回值可以区分空值命中、未命中和 Redis 故障。

~~~go
store, err := cache.New(client, "catalog_v1")
if err != nil {
    return nil, err
}
return store.Remember(ctx, "item/"+id, time.Minute, func(ctx context.Context) ([]byte, error) {
    return repository.ReadJSON(ctx, id)
})
~~~

- `Set` 和 `Remember` 要求正 TTL，最小 1 毫秒，向下取整至毫秒。覆盖与删除同时撤销旧的回填资格。数据库更新后，可在事务提交回调中调用 `Delete`，另行处理删除失败和重试。
- `Remember` 在未命中时竞争同键 30 秒回填租约。等待方约每 20 毫秒复查，调用方应给上下文设置截止时间。持有者再次检查缓存后才加载。回调应幂等，避免递归加载同一个键。
- 回调失败不会写入缓存。加载期间若租约过期、键被删除或被新值覆盖，旧结果无法写入，调用方会得到 `cache.ErrLost`。回调已产生的外部操作不受此检查保护。
- `Acquire(ctx, key, ttl)` 申请独立的业务锁。有持有者时返回 `cache.ErrBusy`。`Renew` 和 `Release` 用 Redis 脚本在同一次操作中核对随机令牌及续期或删除。租约过期或换任后，旧持有者调用这两个方法都会收到 `cache.ErrLost`。调用方自行续期，失去租约后停止相关操作。外部数据仍要依靠事务、版本或幂等键防止重复写入。

本轮限单实例 Redis，未覆盖故障转移、跨副本一致性、批量缓存、注解和前缀清空。`hf:cache:{命名空间}:` 下的 `value:`、`fill:`、`lock:` 分开存放。相同业务键可同时存在缓存和业务锁。

## 会话

下面的处理器假设 `manager` 已通过 `session.New(client, session.Options{Namespace: "shop", TTL: 30 * time.Minute})` 构建完毕。

~~~go
func visit(r *http.Request) (web.Response, error) {
    s, err := manager.Load(r)
    if err != nil {
        return web.Response{}, err
    }
    s.Flash("notice", "已保存")
    resp := web.Text(http.StatusOK, "ok")
    if err := s.Commit(r.Context(), &resp, session.Save); err != nil {
        return web.Response{}, err
    }
    return resp, nil
}
~~~

| 操作 | 行为 |
| --- | --- |
| `Load` | 从 Cookie 读取 40 位小写十六进制 ID。缺失、格式不符、过期和未知 ID 均分配新 ID。重复 Cookie、读取失败和损坏记录返回错误 |
| `Set`、`Get`、`Delete` | 顶层字符串字段，写入同名键会替换其临时状态。持久化字段须为有效 UTF-8，完整 JSON 记录最多 64 KiB。持久字段和临时字段均允许空字符串。Redis 记录中的字段值为 `null` 或其他非字符串时，加载失败 |
| `Now`、`Flash` | 前者仅当前请求可见，后者在当前请求和保存后的下一次请求可见。只读不提交时临时字段仍保留 |
| `session.Save` | 写回数据，更新随机版本、Redis TTL 和 Cookie。单纯加载不会续期 |
| `session.Rotate` | 将字段保存至新 ID 并撤销旧 ID，适用于身份变化 |
| `session.Invalidate` | 删除现有记录、清空本地字段并让 Cookie 失效 |

`Commit` 在 Redis 成功后追加 `Set-Cookie`，保留其他 Cookie。直接使用 `net/http` 时，在写出响应前调用同名的 `s.Save(ctx, w)`、`s.Rotate(ctx, w)` 或 `s.Invalidate(ctx, w)`。一个请求对象只允许一次成功提交。失败时应丢弃预备响应，按业务处理错误。

默认 Cookie 名为 `hf_session`，限定当前主机、`Path=/`、`Secure`、`HttpOnly`、`SameSite=Lax`。仅本机 HTTP 验证时显式使用 `InsecureHTTP: true`。TTL 使用正整数秒。Cookie 仅携带随机 ID，Redis 的 `hf:session:{命名空间}:` 保存带版本的 JSON。PHP 原生会话采用不同编码，切换前需规划独立 Cookie 名和旧会话过渡。

并发请求各自读取快照。提交脚本比较读取时的完整记录，包括每次提交都会改变的版本。旧快照、已轮换或已失效的 ID 返回 `session.ErrConflict`，不会写 Cookie。遇到冲突需重新读取再判断是否合并，避免直接重放业务副作用。网络中断可能导致提交结果未知，应核实后再决定。此处未实现登录认证、CSRF 防护或文件驱动。

## 复测与参考

在仓库根目录运行。第二条命令仅连接隔离的 `127.0.0.1:16379`，每次创建随机测试命名空间，按键清理。

~~~bash
GOWORK=off go test -race ./src/cache ./src/session
GOWORK=off M8_LIVE=1 go test -race -count=1 -v ./src/cache ./src/session
~~~

[缓存用例](../../../src/cache/cache_test.go) 用两个客户端发起 24 路同键加载，检查一次回源、换任后旧令牌失效以及冲突回填。 [会话用例](../../../src/session/session_test.go) 检查三次请求中的临时字段、并发提交、续期、过期、换 ID、注销和 Cookie 行为。

固定版本参考 [RedisDriver](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/cache/src/Driver/RedisDriver.php)、[Session](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/session/src/Session.php)、[FlashTrait](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/session/src/FlashTrait.php)、[缓存文档](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/cache.md)及[会话文档](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/session.md)。
