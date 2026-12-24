# M6 · 按场景接入扩展

[验收结果与记录](../../plans/m6/README.md) · [108 组件清单](../../plans/m6/Hyperf_Go_M6_108组件迁移进度.csv) · [应用装配](../../src/wired/zz_hyperf.gen.go) · [发行与迁移](release.md)

在同一主模块中按需引入能力。订单示例用同一个 `shop` 程序提供 HTTP、长连接、凭据导出和文档命令。独立应用可以直接导入 `github.com/huangdijia/hyperf-go/src/...`，无需导入订单示例或实验模块。

| 迁移入口 | 可用能力 | 切换前先核对 |
| --- | --- | --- |
| [长连接](connections.md) | WebSocket 服务端与客户端、Socket.IO 命名空间、房间、ACK 和 Redis 广播 | 确认客户端版本和传输方式，区分连接写入和业务送达 |
| [查询、契约与开发工具](#订单查询) | GraphQL 变量、批量加载、按服务生成 OpenAPI、文件监听 | 保留字符串 ID 和金额，处理部分错误。开发重启只管理直接子进程 |
| [存储](storage.md) | Elasticsearch、Scout、文件和预签名对象 | 事务回调、删除版本、重建期间的写入和签名服务 |
| [语言与模板](presentation.md) | Carbon、Constants、RPN、Translation、View、View Engine | 对比四处已确认的行为差异，复杂模板人工迁移 |

## 订单查询

请使用[隔离环境](../m4/infra/README.md)的空 MySQL 与 Redis。`bash scripts/live.sh` 会初始化测试表并运行全链路。运行后继续使用同一实例，以下演示读取测试已写入的合成订单。示例的容器启动会检查两种服务，含文档命令。纯 Go 库可单独使用。

~~~bash
export HF_PORTAL_TENANT=demo
go build -o /tmp/shop ./src/cmd/shop
/tmp/shop serve 127.0.0.1:19503
~~~

在另一个终端执行。

~~~bash
export HF_PORTAL_TENANT=demo
curl -fsS http://127.0.0.1:19503/graphql -H 'Content-Type: application/json' \
  --data '{"query":"query Read($id:String!){order(id:$id){id amount note}}","variables":{"id":"9007199254741681"}}'
out=$(mktemp -d)
/tmp/shop receipt 9007199254741681 zh_CN "$out"
cat "$out/9007199254741681.html"
/tmp/shop openapi orders > "$out/orders.json"
/tmp/shop openapi portal > "$out/portal.json"
/tmp/shop realtime 127.0.0.1:9502
~~~

固定租户来自启动配置。未设置 `HF_PORTAL_TENANT` 时，合法的 `POST /graphql` 请求返回 404，`receipt` 和 `realtime` 拒绝启动。示例仅供本地隔离使用，没有实现账号鉴权。对外提供查询前需接入身份、租户授权、请求超时和查询复杂度限制。

[订单查询](../../src/modules/checkout/portal.go) 的 `order(id: String!)` 接受规范的非零十进制 uint64 字符串。同一查询的多个别名按 ID 去重，执行带租户条件和参数占位符的批量 SQL。找不到或租户不匹配返回 `null`，非法 ID 会产生对应字段的 `errors`。客户端要同时检查 `data` 和 `errors`。金额按十进制字符串返回。上述示例金额为 `1234567890123456.7890`。收据使用订单 ID、金额和备注，模板转义备注内容，在指定目录内原子替换同名文件。

## GraphQL 与 OpenAPI 的边界

- [GraphQL](../../src/graphql) 复用 graphql-go 的 schema 和执行器，用 `Endpoint.Handle` 对接 `web.Handler`。`Prepare` 每次创建独立 Loader。并列字段返回 `Load(key)` 延迟函数，同批仅取一次，遗漏键解为 null。订单例子最多接受 64 个不同键。不要跨请求共享或在批量读取回调中递归调用同一个 Loader。
- 对应 [Hyperf GraphQL](https://hyperf.wiki/3.1/#/zh-cn/graphql) 的单个 JSON 操作，支持 `query`、`variables` 和 `operationName`。schema 和 resolver 显式定义。没有自动扫描 GraphQLite 注解、订阅或批量 HTTP 操作。框架先按默认 1 MiB 上限读取 JSON。订单处理再检查 16 KiB，进入处理函数后设置 3 秒上下文。请求体大小不代表查询成本。
- [Swagger](../../src/swagger) 生成 OpenAPI 3.0.3 JSON。`Generate` 先选服务再检查路径参数、重复操作、状态码、必填字段和数组元素等。路由和请求体通过[显式声明](../../src/modules/checkout/contracts.go) 登记。只覆盖 [orders](../../plans/m6/orders.openapi.json) 的 `POST /orders` 与 [portal](../../plans/m6/portal.openapi.json) 的 `POST /graphql`，GraphQL 响应只描述外层结构。未自动推断完整业务校验、生成 UI 或转换 PHP 属性。
- `TestOpenAPI` 按字节对照归档。需要更新时先复核契约差异，用上面的命令重新导出两份 JSON，再以 `openapi-spec-validator==0.7.2` 校验。应用入口另测 HTTP 201、422 和字段级错误。

## 开发期重启

[Watcher](../../src/watcher) 可通过 `hf watch DIR -- COMMAND [ARG...]` 启动。DIR 是监听范围，子进程沿用当前工作目录。以仓库根目录为例，使用明确指定的构建脚本，最后用 `exec` 让服务接收停止信号。

~~~bash
tmp=$(mktemp -d)
go build -o "$tmp/hf" ./src/cmd/hf
export HF_DEMO_BIN="$tmp/shop"
"$tmp/hf" watch src -- bash -ec 'go build -o "$HF_DEMO_BIN" ./src/cmd/shop && exec "$HF_DEMO_BIN" serve 127.0.0.1:19503'
~~~

默认每 300 ms 比较内容摘要，稳定 500 ms 后重启。处理新增、修改和删除，忽略隐藏目录、`vendor`、`node_modules`、`archive`、`wired`、`*.gen.go` 和 `*.pb.go`。注解变动需在构建步骤加入 `hf generate .`。复用 [process.Run](../../src/process) 先向直接子进程发送 SIGTERM，默认 5 秒后强制结束并回收，收到退出结果后再启动下一次。构建失败会等下次修改。未管理孙进程、热替换内存状态或承诺零停机。

## 复测

在根目录执行。安装脚本要求新的绝对目录，默认 Linux x86-64。真实服务测试必须使用隔离实例。

~~~bash
bash scripts/check.sh
bash scripts/live.sh
export HYPERF_PHP_HOME="$(mktemp -d)/php"
bash src/archive/m2/verify/php-runtime/setup.sh
python3 scripts/m6-sources.py
M6_CONNECTION_REDIS=127.0.0.1:16379 bash scripts/m6-connections.sh
GOWORK=off go test -race -count=1 -v ./src/view -run '^TestHyperfPresentation$'
M3_LIVE=1 M3_DB_PORT=13306 bash scripts/m6-services.sh
~~~

长连接验证需要 Node、npm 和 Redis。存储脚本使用临时 Python venv，依赖 curl、unzip、tar 和非 root 用户，会下载并校验固定版本的 Elasticsearch 和 RustFS。`scripts/m6-sources.py` 额外联网复核上游，文档更新应人工查看差异。`python3 scripts/m6-records.py --check` 在离线环境验证清单和记录。GitHub 的普通推送运行双版本构建、记录和订单回归。提交消息含 `[m6-live]` 或手动派发时追加跨语言、OpenAPI 及存储服务测试。
