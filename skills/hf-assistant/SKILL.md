---
name: hf-assistant
description: 使用 Go 框架 HF（github.com/hyperf/hf）创建、开发、调试和测试业务应用。仅在项目已使用 HF 或用户明确要求采用 HF 时启用。Use for building and maintaining HF Go applications, including HTTP, DI, AOP, database, queues, RPC, testing and deployment. Skip unrelated Go projects and PHP-only Hyperf work.
---

# HF 业务应用开发助手

先读项目的 `AGENTS.md` 和最近的 `go.mod`。模块名是 `github.com/hyperf/hf` 时检查是否位于框架源码或应用的随附运行时中。应用通常直接依赖该模块，可能用 `replace` 指向 `./framework`。遇到无关的嵌套模块就停止向上推断。没有 HF 依赖且用户未要求引入 HF 时，不套用下列约定。

1. 先看相邻业务模块和测试，确认项目的目录结构、依赖版本和编码约定。沿用现有分层和错误处理方式，把业务改动放在应用模块中。
2. 在应用根目录用 `hf version`、`hf list --json` 和 `hf help` 核对工具。优先用当前依赖的 `go doc` 查 API。旧项目仍导入 `github.com/hyperf/hf/src/...` 时，先确认迁移范围，请勿混用两个版本。
3. 从下方选最接近任务的主题。先读这一份，遇到跨组件问题再沿链接补读。旧名称如 `hf-http` 是主题标识。每个主题都提供实施步骤、两组验收场景和失败清理方法。
4. 保留本地修改。更新声明后执行 `hf generate .` 和 `hf check .`，勿手改生成物。涉及切面时用 `hf aop check` 核对包装和绑定，按项目选择 `go test ./...` 或编译期切面所需的 `hf go test ./...`。报告实际运行结果、跳过项和未测边界。失败时给出最小复现。
5. 只使用合成数据，禁止输出秘密。触及外部服务、数据库迁移、队列消费或发布前确认授权和恢复办法。

## 可运行示例

- [新建一个最小 HF 应用](references/example-project.md)
- [给已有 HTTP 服务增加带校验的接口](references/example-http.md)
- [库存不足时回滚数据库事务](references/example-database.md)
- [队列任务首次失败后重试](references/example-queue.md)
- [排查测试启动时的配置错误](references/example-testing.md)

## 按任务查找主题

### 入门、工具与项目结构

- [hf-project · 选择骨架并创建第一个应用](references/hf-project.md)
- [hf-cli · 定位实际运行的 hf 并选择升级渠道](references/hf-cli.md)
- [hf-dev · 本地开发进程与重建](references/hf-dev.md)
- [hf-components · 添加、发布和移除组件](references/hf-components.md)
- [hf-modules · 从业务声明追踪模块装配](references/hf-modules.md)
- [hf-commands · 把业务命令交付到应用二进制](references/hf-commands.md)

### 配置、装配与运行时

- [hf-config · 追踪配置的有效来源](references/hf-config.md)
- [hf-di · 选择接口实现与资源所有权](references/hf-di.md)
- [hf-context · 并行调用与请求数据隔离](references/hf-context.md)
- [hf-events · 按优先级分发类型事件](references/hf-events.md)
- [hf-lifecycle · 规划启动回滚与优雅停机](references/hf-lifecycle.md)
- [hf-toolkit · 订单批处理、金额与标识符](references/hf-toolkit.md)

### HTTP 与接口契约

- [hf-http · 从声明到可访问的路由](references/hf-http.md)
- [hf-validation · 明确输入来源、授权和关联规则](references/hf-validation.md)
- [hf-middleware · 安排多层鉴权与审计](references/hf-middleware.md)
- [hf-response · 统一错误映射与写出后的诊断](references/hf-response.md)
- [hf-api · 对照路由、资源投影与 OpenAPI](references/hf-api.md)
- [hf-files · 限制上传并安全保存或交付文件](references/hf-files.md)

### 数据库、缓存与一致性

- [hf-database · 仓储、分页与连接池](references/hf-database.md)
- [hf-orm · 模型快照、部分保存与关联](references/hf-orm.md)
- [hf-migrations · 规划可审查的数据库变更](references/hf-migrations.md)
- [hf-cache · 进程内 LRU、Redis 回填与持久化失效](references/hf-cache.md)
- [hf-redis · Redis 客户端、会话与故障转移](references/hf-redis.md)
- [hf-data-recovery · 定位读与提交结果对账](references/hf-data-recovery.md)

### 任务、消息与 RPC

- [hf-queue · 注册任务与可靠消费](references/hf-queue.md)
- [hf-brokers · RabbitMQ 原始消息发布与消息代理选型](references/hf-brokers.md)
- [hf-queue-recovery · 代理进度、业务账本与迟到确认](references/hf-queue-recovery.md)
- [hf-schedule · 跨实例时刻与依赖任务](references/hf-schedule.md)
- [hf-rpc · JSON-RPC 与 PHP Hyperf multiplex 服务](references/hf-rpc.md)
- [hf-grpc · 复用已有 protobuf 契约](references/hf-grpc.md)

### 服务协作与外部系统

- [hf-discovery · 服务注册回滚与节点刷新](references/hf-discovery.md)
- [hf-governance · 分离限流、摘除与熔断](references/hf-governance.md)
- [hf-config-center · 配置快照刷新与本地回退](references/hf-config-center.md)
- [hf-realtime · 握手、房间与连接生命周期](references/hf-realtime.md)
- [hf-http-client · 出站请求与 HTTP/2 多路复用](references/hf-http-client.md)
- [hf-search · 按提交版本维护商品搜索索引](references/hf-search.md)

### 切面、扩展与迁移

- [hf-aop · 编译期织入与目标审计](references/hf-aop.md)
- [hf-weaving · 保留原方法行为的切面迁移](references/hf-weaving.md)
- [hf-graphql · 按请求批量加载 GraphQL 字段](references/hf-graphql.md)
- [hf-view · 翻译与可信 HTML 模板](references/hf-view.md)
- [hf-php-migration · 从 PHP 组件契约确定 Go 替代范围](references/hf-php-migration.md)
- [hf-debug · 分离工具、源码与旧部署包故障](references/hf-debug.md)

### 验证、可观测性与交付

- [hf-testing · 跨入口回归与外部服务实测](references/hf-testing.md)
- [hf-ci · 让独立应用的验收可复现](references/hf-ci.md)
- [hf-observability · 关联日志、指标与追踪链路](references/hf-observability.md)
- [hf-sentry · 诊断 Sentry 采样与发送瓶颈](references/hf-sentry.md)
- [hf-performance · 拆分恢复窗口的尾延迟](references/hf-performance.md)
- [hf-deployment · 从独立制品预检、停机与回退](references/hf-deployment.md)
