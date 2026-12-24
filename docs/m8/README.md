# M8 · 通用组件与应用接入

[验收与原始记录](../../plans/m8/README.md) · [108 组件矩阵](../../plans/m8/Hyperf_Go_M8_108组件迁移进度.csv) · [API 变化](../../plans/m8/api-additions.txt) · [M7 快速开始](../m7/README.md)

M8 在同一主模块添加 9 个包。业务代码继续使用 `hf` 生成装配。现有应用可以逐项采用这些能力，默认不会替换原有异常处理。

| 入口 | 本轮实现 |
| --- | --- |
| [通用工具](foundation.md) | logger、stringable、macroable、serializer |
| [表单与资源](validation-resource.md) | validation、resource、分页与条件字段 |
| [数据库](database.md) | database，MySQL 单表读写、显式事务和结构迁移 |
| [缓存与会话](cache-session.md) | cache、session，含单 Redis 实例的限时锁 |
| [HTTP 适配](../../src/web/json.go) | JSON 绑定和响应、字段错误、异常处理链 |

## 从空目录创建订单应用

在仓库根目录运行。使用 Go 1.26.12 或 1.27.0，首次构建工具需要依赖缓存。默认脚手架内嵌纯标准库子集，包括本轮 6 个通用包和 database。使用数据库时仍需自行提供 SQL 驱动。需要完整 Redis 组件时可按[模块接入指引](../m7/release.md)引入主模块。

~~~bash
work=$(mktemp -d)
export GOWORK=off
go build -o "$work/hf" ./src/cmd/hf
"$work/hf" new "$work/demo" example.org/demo
cd "$work/demo"
"$work/hf" doctor
go test ./...
go run . serve 127.0.0.1:19503
~~~

在另一终端提交一张金额错误的订单。

~~~bash
curl -i http://127.0.0.1:19503/orders -H 'Content-Type: application/json' \
  --data '{"id":"42","amount":"0.00"}'
~~~

服务返回 HTTP 422。下面展示解析后的字段。将金额改为 `"12.34"` 即可继续[创建与查询收据](../m7/demo.md)。

~~~json
{"status":422,"message":"Unprocessable Entity","errors":{"amount":["amount"]}}
~~~

### 统一响应与异常

[模板](../../src/templates/modules/transport/ledger.go.tmpl) 提供 `*web.ExceptionChain`，内核在启动后复制处理器列表。自定义处理器按顺序尝试，返回 true 时停止。建议把 `web.JSONExceptions(log)` 放在最后。未提供该类型的项目保持既有文本行为。已有离线项目升级依赖后仍保留自己的模板和处理器。

`web.BindJSON` 对请求体单独设置上限，只接受 application/json。解析后由 `FormRequest` 先授权再验证。全局 JSON 大小和语法检查仍先于路由执行。成功时通过 `resource.Project` 或 `resource.One` 选择字段，再调用 `web.JSON`。HTTP 与 CLI 的成功收据保持 id、amount、label 三个字段。

| 状态 | 处理 |
| --- | --- |
| 400 / 413 / 415 | 非法 JSON 或类型、超出上限、媒体类型不符 |
| 403 / 422 | 表单授权被拒、字段规则失败。只有校验错误附加字段错误码 |
| 404 / 405 / 409 | 资源不存在、方法错误、订单冲突等应用错误 |
| 408 / 500 | 上下文取消或超时、未识别错误或 panic。默认不向客户端返回原始错误 |

订单模板把错误正文从文本改成 JSON，按原始文本判断错误的客户端需适配。框架为同步缓冲式 HTTP 提供异常链。流式连接、RPC 和异步处理器仍使用各自协议。

## 在 shop 中运行商品模块

[商品模块](../../src/modules/products/products.go) 复用现有 SQL 和 Redis 客户端。请在隔离空实例上执行，见[环境说明](../m4/infra/README.md)。MySQL 使用回环端口 13306，Redis 使用 16379。以下命令会创建商品和迁移历史表。服务启动期间不会自动迁移。

~~~bash
go build -o /tmp/hf-shop ./src/cmd/shop
/tmp/hf-shop products-migrate
/tmp/hf-shop product-put 42 '深圳'
/tmp/hf-shop serve 127.0.0.1:19503
~~~

在另一终端执行 `curl -i http://127.0.0.1:19503/products/42`。服务查询缓存并在未命中时读取 MySQL，将商品和当前会话的浏览次数返回。更新商品会在 SQL 提交后删除缓存。演示使用 `__Host-shop` 安全 Cookie，跨请求会话应在 HTTPS 下验证。[端到端用例](../../src/modules/products/products_test.go) 使用 Go 测试 TLS 服务，包含两个独立 Cookie 容器。CLI 示例只在本机 HTTP 展示首次请求。

写入租约降低并发争抢，最终一致性仍取决于 SQL 主键、事务和回填保护。提交后缓存失效失败会返回带事务状态的错误，旧值可能保留到一分钟过期。调用方需核对数据库再处理，不应盲目重放。商品路由单独启用 JSON 异常，原有订单、RPC、门户契约继续复测。

## 升级检查

- M8 的 [API 基线](../../plans/m8/api.txt) 记录 58 个包、912 条导出声明及字段，相对 M7 增加 158 条。在 M8 历史提交中可使用 `go run ./src/internal/apicheck -check plans/m8/api.txt` 核对。当前主线见 [M9 验收](../../plans/m9/README.md)和[商品升级顺序](../m9/README.md)。范围为 Linux amd64、默认构建标签、关闭 CGO。该检查不覆盖行为、ABI 或所有平台。
- [发行演练](../m7/release.md) 沿用 `v0.1.0-alpha` 作为本地代理版本。使用对应提交的构建文件区分预览，不创建公共标签。M7 项目升级和回退见[复测命令](../../plans/m8/README.md)。
- 使用新脚手架时，订单持久化仍仅适用于单写入进程。商品示例及自动化测试只操作隔离数据。生产环境需要独立配置连接、权限、错误策略与数据恢复流程。
