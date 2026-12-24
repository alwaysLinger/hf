# 搜索、模型同步和文件存储

[阶段入口](README.md) · [Go 1.26.12](../../plans/m6/storage-go126.txt) · [Go 1.27.0](../../plans/m6/storage-go127.txt)

## 迁移对应关系

| Hyperf 入口 | Go 入口 | 验证重点 |
| --- | --- | --- |
| [Elasticsearch](https://hyperf.wiki/3.1/#/zh-cn/elasticsearch) · [ClientBuilderFactory](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/elasticsearch/src/ClientBuilderFactory.php) | [elasticsearch.New](../../src/elasticsearch/client.go) | 注入 HTTP 客户端、严格映射、逐条结果、连接归属 |
| [Scout](https://hyperf.wiki/3.1/#/zh-cn/scout) · [ModelObserver](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/scout/src/ModelObserver.php) | [scout.Projector](../../src/scout/projector.go) | 提交后索引、版本冲突、删除和恢复、停写重建 |
| [Filesystem](https://hyperf.wiki/3.1/#/zh-cn/filesystem) · [FilesystemFactory](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/filesystem/src/FilesystemFactory.php) | [filesystem.Storage](../../src/filesystem/storage.go) · [Objects](../../src/filesystem/objects.go) | 本地私有文件、流式读写、短效签名链接 |

## 搜索写入与重建

把服务地址和配置好的 `*http.Client` 交给 `elasticsearch.New`。认证、CA 和代理由注入的客户端管理，生命周期由调用方负责。传入 `nil` 会创建独立连接池，默认超时 10 秒，应用退出时调用 `Close`。客户端实现所需的 REST 子集，使用单一索引或别名，限制单次响应为 16 MiB。客户端未实现集群嗅探、自动重试或完整 SDK。

~~~go
// p 在应用启动时创建。orders 必须预先配置为可写别名。
p := scout.Projector{Engine: client, Index: "orders"}
outcome := data.Within(ctx, db, func(s *data.Scope) error {
    if err := data.Insert(ctx, s, order); err != nil {
        return err
    }
    return p.AfterCommit(s, scout.Change{
        ID: order.ID, Version: int64(order.Version),
        Fields: map[string]any{"tenant": order.Tenant, "amount": order.Amount},
    })
})
~~~

- `AfterCommit` 注册时序列化字段。外层事务或对应保存点回滚会丢弃钩子。`outcome.State == data.Committed` 且 `outcome.Err != nil` 表示 SQL 已提交，修复索引即可。不要重放 SQL。该钩子使用 `data.Within` 的 3 秒预算，没有持久重试。要求崩溃可恢复时，需在同一事务中写入持久事件，再由消费者调用 `Apply`。
- 每条记录使用严格递增的正整数版本，同一版本对应唯一内容。`Bulk` 即使收到 HTTP 200 也会检查每条状态。`Apply` 只忽略明确的版本冲突，其他单项失败通过 `errors.As` 取 `*scout.Failed`，按 `Items` 中的 ID 和错误类型处理。网络超时后结果可能未知。实际发送批次由调用方控制。
- `Deleted: true` 会将原内容替换成仅含 `hf_deleted: true` 的文档，防止迟到消息复活记录。`Projector.Search` 自动过滤逻辑删除。绕过该方法读取原索引仍可看到标记。恢复需更高版本。`hf_deleted` 是保留布尔字段，严格映射必须声明。物理擦除需另行实施。
- 首次初始化调用 `Rebuild(ctx, "", "orders-v1", mapping, snapshot)`，其中 `mapping` 直接提供 Elasticsearch 的 `mappings` 内容。重建时暂停写入，提供包括删除记录的有界完整快照，传旧、新两个物理索引名。写入和刷新成功后一次切换别名。失败时先查别名再清理新索引，旧索引也由部署侧回收。未实现并发增量追赶、模型自动监听、分页查询构造器或跨集群重建。

## 文件存储

`filesystem.NewLocal(dir)` 需要已存在的受信任专用目录，退出时调用 `Close`。`Put(ctx, key, reader)` 写入同目录临时文件，再重命名。新建目录权限为 0700，文件为 0600。读取时由调用方关闭 `Open` 返回的流。仅接受用斜线分隔的相对键。通过 `os.Root` 限制访问范围。测试覆盖越界符号链接、写入中断、取消和临时文件清理。文件系统级持久化保证、受攻击者控制的挂载点或设备文件超出验证范围。

`filesystem.NewObjects(sign, transport)` 通过签名回调接入对象存储 SDK。回调按方法、对象键和时限签发完整 URL，生产环境使用 HTTPS。`Open`、`Put`、`Remove` 请求 5 分钟授权。`SignedURL` 仅支持下载链接，调用方设置有效期。使用有截止时间的上下文，避免记录链接。上传测试采用已知长度的 `strings.Reader`。其他后端是否接受分块传输、需要额外请求头、支持分段上传或 ACL，需独立核验。签名 URL 不改变对象可见性。

## 复测

在仓库根目录执行。未提供依赖时，在线用例会标记 `SKIP`。以下命令只适用于临时回环服务。

~~~bash
export GOWORK=off GOTOOLCHAIN=local
go test -race -count=1 -v ./src/elasticsearch ./src/scout ./src/filesystem

# MySQL 按仓库 live.sh 的 13306 测试配置启动。
# Elasticsearch 8.17.0 使用单节点、回环 9200，隔离测试实例关闭认证。
export M3_LIVE=1 M6_ES_URL=http://127.0.0.1:9200
# 在临时 Python 环境中安装 boto3==1.35.99，指定已校验的 RustFS 1.1.0 可执行文件。
export M6_RUSTFS_BIN=/absolute/path/to/rustfs
python3 scripts/m6-storage.py
~~~

[测试脚本](../../scripts/m6-storage.py) 在 127.0.0.1:19176 启动独立 RustFS，使用临时目录、随机凭据和预签名对象，退出时清理。Elasticsearch 测试创建独立命名的三个索引并在结束时移除。MySQL 用例只写连接级临时表。

两版实测均覆盖 MySQL 8.4.13 回滚与提交对 Elasticsearch 8.17.0 搜索结果的影响、批量写入 201 和 400 并存、失败重建保留原别名、成功切换后拒绝旧版本。单独的错误注入用索引替身验证提交后失败，HTTP 替身验证 429、响应错序、重定向等。RustFS 1.1.0 实测读回 196608 字节，删除后 GET 返回 404，畸形签名返回 400。结果限于该 S3 兼容实现。未验证公有云 S3、OSS、COS 或 PHP 与 Go 双向互操作。
