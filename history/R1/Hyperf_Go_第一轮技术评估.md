# 用 Go 重写 Hyperf｜第一轮技术评估

2026-12-23　·　Hyperf v3.2.9　·　应用骨架 v3.2.0　·　源码与文档静态评审

## 决策摘要

**建议批准一个范围受限的第二轮原型，暂缓全量重写。** 先把 Go 版 Hyperf 定义成一套可以接入已有服务的工具，负责解释依赖来源、生成有类型的装配代码、检查哪些业务调用会绕过事务或缓存。HTTP、数据库驱动、队列客户端和观测系统先用已有实现。现阶段没有证据支持迁移现有 PHP 应用，也没有性能提升数据。

理由可以用一个例子说明。房源咨询接口把两次写入交给同一服务，事务标记在内部的 Save 方法上。PHP 的代理可以改写被调用的方法体。在 Go 里，只给服务接口套一层装饰器，服务内部直接调用 Save 时可能绕过事务。正常请求仍返回成功，只有第二次写入失败时才会暴露差异。**最有价值的能力，是在上线前就告诉工程师哪一次调用缺少保护，以及应该改哪里。**

| 决策问题 | 本轮判断 | 证据强度 |
| --- | --- | --- |
| 核心能力能否用 Go 承接 | 能承接明确的组件注册、生命周期、依赖装配及接口边界上的方法增强。透明拦截任意调用和直接运行 PHP 插件均不作承诺 | 已核对 PHP 实现与 Go 机制。组合方案未运行 |
| 是否再造整套服务框架 | 暂缓。成熟方案已覆盖路由、服务生成、治理与可观测性的大量需求 | 八个框架抽样核对。尚无用户采用意愿或开发效率实测 |
| 是否值得做独立工具 | 值得小范围验证。对照组要允许 GoFrame 或 Kratos 搭配手写装饰器和现有工具 | 工程假设。若没有额外发现漏配、缩短排错或减少重复工作，应停止扩张 |
| 存量应用怎么处理 | 维持 PHP 基线。可先在独立服务或版本化协议边界做增量试点 | 未查看任何企业私有代码、流量、成本或事故数据 |

### 四个足以改变范围的发现

1. **108 个包只说明盘点范围。** 官方骨架直接要求其中 10 个，沿主仓运行依赖递归展开共 34 个。余下 74 个未被这组运行依赖引入。即便是骨架范围内，也有可直接交给 Go 的语言工具。不能用 108 乘平均人日来报项目预算。
2. **配置提供者是最广泛的扩展入口。** 86 个包声明配置提供者，11 个包在本包提供者中明确列出切面。组件装配与切面改写应分开决策，前者可以先交付，后者只覆盖有清晰边界的方法。
3. **最危险的偏差可能发生在成功响应之后。** 内层事务发出提交事件，外层仍可能回滚。队列处理超时后，原消费者也可能已发出通知。要把数据库事实、发件箱记录和外部副作用放在同一次验收里。
4. **已有 Go 资产值得先用。** Hyperf 组织已有 roc、GoTask 及 Go 工具包。已有基础可用于研究协议互通或局部迁移。不能从仓库存在推断与目前部署版本兼容。

立项评审可先看本节和末尾的“路线选择与第二轮边界”。框架维护者看依赖图、内核与运行时章节。组件负责人可在随附的离线地图中按包查上下游，在 CSV 中筛选方案、优先级和证据。

## 一、基线和统计口径

| 样本 | 固定依据 | 本轮做了什么 |
| --- | --- | --- |
| [hyperf/hyperf v3.2.9](https://github.com/hyperf/hyperf/commit/111f4122bbd2551726df980a01c040e88bdb4d09) | 2026-12-22 的 [版本变更](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/CHANGELOG-3.2.md#L1-L16)，提交 111f4122bbd2551726df980a01c040e88bdb4d09 | 核对 Git 标签、源码归档提交与完整 Git 树，按 Git blob 校验组件清单与 src PHP 文件 |
| [hyperf/hyperf-skeleton v3.2.0](https://github.com/hyperf/hyperf-skeleton/blob/855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0/composer.json) | 提交 855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0 | 阅读应用入口、路由、配置及安装器。以原始 require 为根，未执行安装器交互选配 |
| [在线中文文档](https://hyperf.wiki/3.1/#/zh-cn/) | 本次首页跳转到 /3.1/，/3.2/ 返回 404。[在线升级说明](https://hyperf.wiki/3.1/zh-cn/upgrade/3.2.md) 也包含 3.2 变更 | 抽取 103 份中文 Markdown 逐字节比对，全部与固定源码树相同。排除历史日志、部署教程、SDK、图片目录及旧版升级说明。比对相同不代表每个示例都符合实现 |
| [官方测试目录示例](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/tests) | 递归树未截断。归档排除部分文件，另按 Git 树核实测试路径，并补齐 4 个 ide-helper 开发文件 | 统计 100 个包里的 456 个 `*Test.php` 文件，核对正文引用的上游测试及关键断言。没有执行 PHP、Go 或压测用例 |

### 组件范围怎样计算

遍历主仓 `src/*/composer.json`，按包名去重得到 108 项。[根清单](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/composer.json) 的 replace 仅有 106 项，另两个是 [helper](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/helper/composer.json) 和 [polyfill-coroutine](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/polyfill-coroutine/composer.json)。这里统计源码组件，未假设 108 个包都独立发布了同名版本。

主仓内部的 537 条边仅表示各包 require 中直接声明的主仓依赖。不包括 PHP 扩展、第三方库、suggest、require-dev 或执行时动态加载。骨架还直接要求主仓之外的 engine 与 laminas-mime，另在开发依赖中列出 devtool 和 testing。[安装脚本](https://github.com/hyperf/hyperf-skeleton/blob/855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0/installer/Script.php) 会根据选项改变依赖。因此，34 不能用作现网安装数量或最小可运行集。

| 领域（按主要职责单选） | 组件 | 骨架涉及 | src 内 PHP 文件 | 测试文件 | 声明提供者 | 具体切面 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 装配与运行时 | 15 | 14 | 281 | 68 | 9 | 2 |
| Web 与网络 | 17 | 5 | 332 | 75 | 17 | 1 |
| 数据库与缓存 | 15 | 4 | 371 | 101 | 13 | 6 |
| 消息与任务 | 9 | 0 | 249 | 40 | 9 | 2 |
| RPC 与服务治理 | 19 | 0 | 305 | 63 | 17 | 3 |
| 配置中心 | 6 | 0 | 43 | 10 | 6 | 0 |
| 开发工具与观测 | 9 | 2 | 198 | 32 | 7 | 13 |
| 语言工具与表现层 | 18 | 9 | 188 | 67 | 8 | 0 |
| 合计 | 108 | 34 | 1,967 | 456 | 86 | 27 |

文件计数按 `src/<包>/src/**/*.php` 和 `src/<包>/tests/**/*Test.php` 递归匹配，含直接子文件。统计不等同于代码质量、测试用例数量或覆盖率。清单和目录扫描覆盖 108 项，正文引用了 29 个主仓包的具体实现，其余按清单、文件结构与相关文档提出候选方案。每项的核查层次可在 CSV 查看。

### 框架包与可运行应用之间还差什么

下图只列出部分直接 require 边，箭头由使用方指向被依赖包。完整 537 条边见离线地图和复核包。

```mermaid
flowchart TD
    S["应用骨架"] --> F["framework"]
    S --> H["http-server"]
    S --> C["command"]
    S --> D["db-connection"]
    H --> V["server"]
    H --> E["dispatcher"]
    C --> I["di"]
    D --> I
    D --> DB["database"]
    F --> R["coroutine"]
    V --> R
    I --> R
    I --> P["code-parser"]
    R --> X["context"]
    DB --> X
```

- **只看 framework 会低估范围。** 单独从 [framework](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/framework/composer.json) 展开，含自身只有 6 个主仓包。从 [http-server](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/composer.json) 展开为 19 个，均未包含 di。骨架通过 [command](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/command/composer.json) 和 [db-connection](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/db-connection/composer.json) 等路径把 di 带进来。若裁剪 CLI 和数据层，必须重新检查 [容器入口](https://github.com/hyperf/hyperf-skeleton/blob/855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0/config/container.php) 的直接需求。
- **只看 require 也会低估运行依赖。** [async-queue](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/composer.json) 没直接依赖 redis，但 [RedisDriver](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/Driver/RedisDriver.php#L13-L57) 需要 RedisFactory。以骨架为基础再显式选用 async-queue、redis、validation、tracer、metric，主仓范围会从 34 变成 40，新增还包括 translation。这个假设用来说明选配影响，未做安装验证。
- **高频依赖优先明确语义。** 直接依赖 contract、support、context 的包分别有 83、69、51 个，直接要求 di 的有 13 个。前两者包含语言工具或小接口，在 Go 中可分散到使用方。上下文影响身份、连接、取消和追踪，须优先建立统一规则。
- **不能逐包照搬依赖方向。** [collection](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/collection/composer.json) 与 [stringable](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/stringable/composer.json) 是这张图中唯一非平凡循环。若照搬成相互导入的 Go 包会违反 [Go 导入约束](https://go.dev/ref/spec#Import_declarations)。两边先裁到切片、字符串及必要的命名转换函数，独立写兼容样例。

### 从组件自动发现走到可诊断装配

[Composer 辅助类](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/support/src/Composer.php#L39-L115) 从锁文件读取包元数据。[ProviderConfig](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/config/src/ProviderConfig.php#L34-L83) 筛选可加载且有 `__invoke` 的提供者，递归合并配置，并对 dependencies 另行处理。[PriorityDefinition](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Definition/PriorityDefinition.php) 决定多个候选实现的优先级。[应用绑定](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Definition/DefinitionSourceFactory.php) 最后可按键替换。

86 个提供者声明中，85 个存在惯例路径下的 ConfigProvider.php。[dag 的清单](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/dag/composer.json) 声明 Hyperf\\Dag\\ConfigProvider，固定树的 [dag/src](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09/src/dag/src) 中未找到对应文件。静态事实仅说明需要检验声明和实际加载是否一致，无法据此认定 DAG 功能失效。

在这 85 份文件中，按键名字面量扫描，54 份出现 dependencies、39 份出现 listeners、35 份出现 publish、16 份出现 commands、11 份出现 aspects。同一文件可以重复计入不同列。另有 [DI 提供者](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/ConfigProvider.php#L26-L57) 在返回配置前就注册 AST 访问器与属性处理器。若只把数组转成 YAML，会丢失这些注册动作。

**建议的最小能力。** 应用明确列出要启用的模块。工具生成有顺序的常规 Go 调用，并提供一份清单，能回答“为什么这个仓储选了 MySQL、谁覆盖了默认值、启用了哪几条规则、哪个构造函数没有提供者”。允许手写同样的注册代码。生成结果与手写结果应跑同一套行为测试。

## 二、内核源码核查

先用 `GET /?user=Deeka` 说明骨架控制器如何读取请求、返回数组和写出响应。随后独立检查事务、缓存及队列的切面代码。骨架示例本身没有执行这些业务操作。最影响重写范围的有两个事实。其一，容器可以共享控制器，当前请求却必须按调用隔离。其二，Hyperf 可以改写被调用方法本身，Go 接口包装器只能拦到经过它的调用。若业务要求原样保留后一种语义，通用 Go 装饰器无法单独满足。

下文按已选版本阅读代码和上游测试，示例响应是按源码推导的期望值。

### 1. 启动时决定哪些代码会实际运行

```mermaid
flowchart TD
    A["加载 Composer 和环境配置"] --> B["合并组件配置与扫描路径"]
    B --> C{"可复用扫描缓存？"}
    C -->|是| E["恢复元数据和代理映射"]
    C -->|否| D["子进程扫描并写入代理与缓存"]
    D --> E
    E --> F["创建容器与命令行应用"]
    F --> G["start 初始化主服务和监听端口"]
    G --> H{"Worker 编号为 0？"}
    H -->|是| I["MainWorkerStart"]
    H -->|否| J["OtherWorkerStart"]
    I --> K["AfterWorkerStart 并唤醒等待请求"]
    J --> K
```

图示采用骨架配置的 Swoole 和默认 Pcntl 扫描路径。替换运行引擎或扫描处理器后，需要重新核对分支。

| 时点 | 实际行为与源码 | Go 版本要保留的能力 |
| --- | --- | --- |
| 加载包 | [应用入口](https://github.com/hyperf/hyperf-skeleton/blob/855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0/bin/hyperf.php#L24-L37) 先运行 [ClassLoader](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/ClassLoader.php#L25-L57)，再加载 [容器配置](https://github.com/hyperf/hyperf-skeleton/blob/855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0/config/container.php#L16-L22)。[ProviderConfig](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/config/src/ProviderConfig.php#L34-L82) 从 Composer 扩展信息取出组件，执行配置提供者并合并结果。 | 让应用能列出装入的组件、来源和覆盖关系。建议显式声明模块，工具可生成普通 Go 注册代码。 |
| 收集元数据 | [扫描配置](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Annotation/ScanConfig.php#L100-L133) 合并组件配置及应用配置。骨架将 [app 目录](https://github.com/hyperf/hyperf-skeleton/blob/855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0/config/autoload/annotations.php#L12-L20) 加入扫描范围。[扫描器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Annotation/Scanner.php#L79-L135) 在启用缓存且已有缓存文件时直接读取，否则默认由 [Pcntl 子进程](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/ScanHandler/PcntlScanHandler.php#L33-L48) 比较文件时间、更新元数据及代理。 | 将可静态确定的操作移到构建阶段。CI 从干净工作区重新生成后检查差异，覆盖删除方法、改名、改变构建条件等情况。[go generate 需显式执行](https://go.dev/blog/generate)。 |
| 准备命令 | [ApplicationFactory](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/framework/src/ApplicationFactory.php#L32-L62) 在有事件分发器时先触发 BootApplication，再合并配置和属性声明的命令，构造控制台。 | 组件只在所属启动阶段打开资源。执行列出路由等命令时，避免无关数据库或队列成为必需依赖。 |
| 初始化服务 | [StartServer](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/server/src/Command/StartServer.php#L37-L55) 委托 [ServerFactory](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/server/src/ServerFactory.php#L35-L59) 初始化，再设置协程钩子并启动。默认 [Server](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/server/src/Server.php#L59-L105) 为主端口发一次 BeforeMainServerStart，为每个端口发 BeforeServerStart，额外端口通过 addlistener 加入。 | 应用级和监听端口级钩子分开。多个端口共用资源时测试一次初始化、部分监听失败后的逆序释放。 |
| 开始接流量 | [WorkerStartCallback](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/framework/src/Bootstrap/WorkerStartCallback.php#L34-L51) 区分 0 号与其他 Worker，完成 AfterWorkerStart 后才唤醒等待者。[退出回调](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/framework/src/Bootstrap/WorkerExitCallback.php#L28-L33) 派发事件后通知等待退出的协程。 | 将启动就绪、停止接收、等待在途请求和关闭资源分开。0 号 Worker 承担的任务须明确为每进程、每副本或全局单次。WebSocket 等已接管连接须[单独通知和等待](https://pkg.go.dev/net/http#Server.Shutdown)。 |

### 2. 路由匹配和控制器执行分属两个时点

[骨架路由](https://github.com/hyperf/hyperf-skeleton/blob/855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0/config/routes.php#L12-L18) 将根路径交给 [IndexController](https://github.com/hyperf/hyperf-skeleton/blob/855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0/app/Controller/IndexController.php#L15-L26)。沿着正常路径，示例请求预期产生含 `method=GET`、`message=Hello Deeka.` 的 JSON。控制器依赖的 [Request 对象](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/Request.php#L593-L605) 在调用时读取当前 RequestContext。若把底层 HTTP 请求放进 Go 单例的成员字段，并发访问将使请求数据相互覆盖。

```mermaid
sequenceDiagram
    participant S as HTTP 入口
    participant K as 核心中间件
    participant M as 中间件链
    participant C as 控制器
    participant E as 异常处理器
    S->>S: 等待就绪并建立请求上下文
    S->>K: 先按方法和路径匹配
    K-->>S: 返回匹配状态和路由信息
    S->>M: 组装全局与已命中路由的中间件
    alt 中间件提前返回
        M-->>S: 直接给出响应
    else 继续执行
        M->>K: 进入核心处理
        alt 命中
            K->>C: 获取实例并绑定参数
            C-->>K: 返回业务结果
            K-->>M: 转换成响应
            M-->>S: 执行后置逻辑
        else 未匹配或未捕获的异常
            K-->>S: 抛出异常并沿调用栈返回
            S->>E: 选择适用的处理器
            E-->>S: 返回异常响应
        end
    end
    S->>S: 发送响应并执行延后清理
```

- **注册顺序。** [DispatcherFactory](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/Router/DispatcherFactory.php#L54-L88) 先收集属性路由，再读取配置文件，按服务名缓存路由分发器。[AutoController](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/Router/DispatcherFactory.php#L114-L146) 默认映射 GET、POST、HEAD，跳过双下划线开头的方法，并给 index 增加短路径。Go 直接暴露全部导出方法容易把辅助函数变成接口，宜由工具列出最终路由供审查。
- **匹配之后才进入用户中间件。** [onRequest](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/Server.php#L85-L113) 先调用 [dispatch](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/CoreMiddleware.php#L71-L107) 写入匹配状态，即使未命中也可运行全局中间件。只有命中时才加载路由中间件。若中间件未提前返回，[处理链](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/dispatcher/src/AbstractRequestHandler.php#L34-L51) 最后调用核心的 process，分开处理未匹配、方法不符和正常路由。Go 接入层须核对 404、405 是否仍经过追踪、跨域等全局逻辑。
- **参数与响应。** [控制器参数](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/CoreMiddleware.php#L263-L283) 先查位置或名称，非空值做类型转换，缺失时依次尝试默认值、容器、允许空值，最后抛错。[数组、字符串、HTML 和已有响应](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/CoreMiddleware.php#L192-L224) 有不同处理。Go 可以生成带类型的绑定器，保留缺失值和零值的区别，统一处理绑定错误。
- **异常和收尾。** [异常分发器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/exception-handler/src/ExceptionHandlerDispatcher.php#L27-L49) 依序判断处理器并支持停止传播。其自身再次抛错时，[入口用 400 兜底](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/Server.php#L114-L146)，上游[测试](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/tests/ServerTest.php#L49-L77) 也做此断言。是否沿用这个状态码须明确。骨架[默认关闭请求生命周期事件](https://github.com/hyperf/hyperf-skeleton/blob/855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0/config/autoload/server.php#L19-L34)，开启后正常路径在匹配后派发 RequestReceived、写出前派发 RequestHandled、协程结束时派发 RequestTerminated。Go 需要定义响应写出前后分别允许什么操作。
- **HEAD 兼容。** 没有专门的 HEAD 中间件时，[按 GET 回退](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/MiddlewareManager.php#L46-L60)。入口要求省略正文，但 [ResponseEmitter](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/ResponseEmitter.php#L31-L48) 里的文件发送分支早于正文开关判断。常规响应与文件响应应分别验证，不能仅靠该分支推断网络侧实际发送内容。

**文档与实现存在分歧。** [中文说明](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/middleware/middleware.md#L63-L67) 限定同一处只能声明一次 `#[Middleware]`。[实际声明](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/Annotation/Middleware.php#L19-L27) 允许重复，[路由工厂](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/Router/DispatcherFactory.php#L240-L263) 会展开多项，禁止同层混用 `#[Middleware]` 与 `#[Middlewares]`。还要区分重复声明与重复执行。在有路由中间件或要求排序时，[排序逻辑](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/src/MiddlewareManager.php#L65-L82) 会对同名类去重，优先级相同按[进入队列的顺序](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/stdlib/src/SplPriorityQueue.php#L32-L49) 处理。直接交给分发器的重复项则能执行两次。对照上游的[路由优先级及 HEAD 测试](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/http-server/tests/Router/MiddlewareTest.php#L93-L188)和[直接分发测试](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/dispatcher/tests/HttpDispatcherTest.php#L57-L90)，第二轮应分别验证这两条入口。

### 3. 把注入、扫描和切面分别核算

三者共用一些底层机制，迁移价值却不同。只重写容器的 `get` 和 `make`，无法自动获得属性注入和业务方法增强。

| 机制 | 源码核查 | Go 映射与代价 |
| --- | --- | --- |
| 绑定、覆盖与实例复用 | [组件依赖](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/config/src/ProviderConfig.php#L60-L83) 内有优先级合并逻辑，但[应用 dependencies.php](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Definition/DefinitionSourceFactory.php#L25-L38) 仍可按键覆盖。[`get` 缓存解析结果](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Container.php#L96-L103)，[`make` 重新解析](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Container.php#L54-L63)，工厂是否返回同一个对象仍由工厂决定。 | 显式区分共享实例、工厂、可选依赖和测试替身。让用户在编译前看见哪个绑定胜出。直接把所有构造函数变成单例会改变行为。 |
| 自动装配 | [构造参数](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Definition/DefinitionSource.php#L67-L84) 只为必填、非内建的具名类型生成引用，[可调用对象和工厂](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Definition/DefinitionSource.php#L104-L144) 另行处理。常规解析路径使用 [DepthGuard](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Resolver/DepthGuard.php#L23-L74) 控制深度，默认阈值 500。 | 静态可见的依赖图在生成时检查歧义和环路并报告完整路径。读取环境配置后才确定的工厂，保留启动失败和资源回收测试。 |
| 属性与方法元数据 | [扫描器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Annotation/Scanner.php#L36-L77) 为类、属性、方法、类常量分别收集元数据，[读取器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Annotation/AnnotationReader.php#L85-L128) 实例化 PHP 属性对象。 | [Go 结构体标签](https://go.dev/ref/spec#Struct_types) 只能随字段声明。路由、事务、重试等方法级信息可用显式注册，或通过构建期分析抽取。须支持重复规则和顺序，并报告声明位置。 |
| 属性注入 | [Inject](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Annotation/Inject.php#L22-L59) 支持必选、可选和懒加载。[属性访问器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Aop/PropertyHandlerVisitor.php#L53-L71) 能生成构造函数或在已有构造函数前部插入处理。[处理逻辑](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Aop/PropertyHandlerTrait.php#L22-L56) 处理本类、Trait 与父类。 | 以构造参数表达必需项，可选依赖明确默认行为，延迟创建用显式工厂。PHP 继承、Trait 覆盖不应直接套用 Go 结构体嵌入。需迁移用户自定义的属性处理逻辑。 |
| 切面改写 | [代理管理器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Aop/ProxyManager.php#L134-L174) 选择候选类，[AST 访问器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Aop/ProxyCallVisitor.php#L162-L198) 把命中的实例或静态方法体封装成闭包再调用代理。它[跳过接口与抽象方法](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Aop/ProxyCallVisitor.php#L276-L284)，[类级规则](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Aop/RewriteCollection.php#L62-L81) 还跳过构造方法。 | 从接口包装器和可显式调用的高阶函数起步。原对象内部调用、直接持有具体类型、包级函数与第三方库内部执行路径，需要改造调用点或另作适配。 |
| 调用顺序 | [ProxyTrait](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Aop/ProxyTrait.php#L23-L63) 首次按类和方法合并匹配、去重、排序并缓存。[连接点](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Aop/ProceedingJoinPoint.php#L36-L78) 能继续下一个切面，也能直接执行原方法。 | 生成工具应输出每个方法的实际执行顺序、未覆盖调用和具体原因。只生成一层统一的 HTTP 中间件会遗漏后台任务与服务内部调用。 |

**为什么调用边界比代理语法重要。** 假设 `Submit()` 内部通过原接收者调用 `Save()`，事务只声明在 `Save()`。Hyperf 在 `Save()` 已命中改写并加载代理文件时，内部调用也会进入事务逻辑。Go 若仅包装了服务对外暴露的接口，原接收者上的 `s.Save()` 会绕过该包装器。此时接口请求仍可能成功，失败时却可能只回滚一部分写入。可选方案有两种，分别是将事务明确放在业务用例入口，或把写入拆到另一个受包装的依赖。后者需要检查所有绕过包装器的引用。依据见 [Go 方法调用规则](https://go.dev/ref/spec#Calls)与 [Hyperf 代理生成测试](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/tests/AstTest.php#L153-L210)。这是静态推导，尚无跨语言运行结果。

### 4. 27 个切面各自解决什么问题

在主仓库 `src/*/src/**/*.php` 的 1,967 个 PHP 文件中（含 4 个 ide-helper 开发文件），按具体类直接继承 AbstractAspect 或实现 AroundInterface 的声明检索，再与各包 ConfigProvider 的 aspects 数组交叉核对。共 13 个包、27 个类，前一类 26 个，后一类 1 个。11 个包的提供者显式列出 23 个类。以下按主要用途归类，数量代表源码定义数，不能推断某个应用实际启用多少切面。

| 用途 | 包与定义数 | 提供者列入数 | 关键证据及迁移取舍 |
| --- | --- | ---: | --- |
| 追踪与指标 | tracer 10、metric 2 | 10 | [tracer 配置](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/tracer/src/ConfigProvider.php#L41-L62) 列出 8 个切面，同时还使用监听器和类映射。[协程追踪](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/tracer/src/Aspect/CoroutineAspect.php#L34-L71) 会改写回调。[指标](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/metric/src/ConfigProvider.php#L43-L46) 另有 2 个。Go 优先使用客户端和框架埋点，显式传递跟踪上下文。 |
| 缓存 | cache 5 | 5 | [Cacheable](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/cache/src/Aspect/CacheableAspect.php#L34-L59) 命中时跳过原方法，[CacheEvict](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/cache/src/Aspect/CacheEvictAspect.php#L32-L57) 先清理再继续执行。若 Go 改成提交后清理，须记录这是可观察的行为变化。 |
| 事务与故障处理 | db-connection、retry、circuit-breaker、rate-limit 各 1 | 4 | [事务](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/db-connection/src/Aspect/TransactionAspect.php#L28-L37) 可指定连接和尝试次数，[重试](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/retry/src/Aspect/RetryAnnotationAspect.php#L30-L61) 可恢复后续调用链。外层重试包内层事务和反过来的效果不同，建议显式规定谁负责重试。 |
| 异步与任务 | async-queue、task 各 1 | 2 | [异步切面](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/Aspect/AsyncQueueAspect.php#L35-L72) 区分生产者和消费者，[任务](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/AnnotationJob.php#L23-L50) 带有 PHP 类名、方法和参数。Go 与 PHP 共存时，先定义版本化消息格式和旧消费端过渡方案。 |
| 属性代理 | di、config 各 1 | 2 | [InjectAspect](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Annotation/InjectAspect.php#L18-L28) 和 [ValueAspect](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/config/src/Annotation/ValueAspect.php#L18-L28) 仅标记代理目标，赋值分别由 [DI 处理器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Aop/RegisterInjectPropertyHandler.php#L30-L53) 和 [配置处理器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/config/src/Listener/RegisterPropertyHandlerListener.php#L28-L48) 完成。可分别用构造参数和配置对象替换。 |
| 日志与会话 | logger、socketio-server 各 1 | 0 | [UdpSocketAspect](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/logger/src/Aspect/UdpSocketAspect.php#L25-L35) 和 [SessionAspect](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/socketio-server/src/Aspect/SessionAspect.php#L24-L34) 未列入各自提供者。官方另有[手动启用会话的示例](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/socketio-server.md#L223-L230)。 |

其余两个未列入各自提供者的类为 tracer 的 DbAspect 和 MethodAspect。上述 PHP 文件中没有检出直接写成 `#[Inject]` 或 `#[Value]` 的使用位置，骨架的 [AbstractController](https://github.com/hyperf/hyperf-skeleton/blob/855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0/app/Controller/AbstractController.php#L20-L29) 则有三个 `#[Inject]` 字段，分别接收容器、请求和响应。这个反差提醒我们，判定属性注入的迁移价值需要抽样真实应用。框架仓库本身无法回答业务代码有多依赖它。

### 5. 第二轮最值得检验的行为

| 验证情形 | 已有依据 | 建议断言 |
| --- | --- | --- |
| 两个用户并发查询并发起子任务 | [Context](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/context/src/Context.php#L40-L62) 可按协程读写。[fork](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/coroutine/src/Coroutine.php#L76-L105) 额外复制上下文，[复制操作](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/context/src/Context.php#L94-L111) 在未传键时会复制全部条目。 | 同步子任务只携带所需身份与链路信息，取消后结束占用。脱离请求的后台任务有自己的截止时间，不保留响应写入器或数据库连接。[Go 请求上下文生命周期](https://pkg.go.dev/net/http#Request.Context) |
| 同一事务中两个仓储依次写入，第二个失败 | [连接解析器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/db-connection/src/ConnectionResolver.php#L41-L71) 按协程和连接名复用连接，协程内延后归还。[Go 事务文档](https://go.dev/doc/database/execute-transactions) 指出直接调用 DB 方法会绕开 Tx。 | 事务内所有写入使用同一个事务对象。分别从接口、内部自调用、队列消费者发起，第二处失败时第一处也不得落库，连接可归还。 |
| 多条缓存清除、一次重试、最后失败 | [3.2.7 变更](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/changelog/3.2.md#L43-L45) 引入可重复的清除规则。删除动作发生在调用后续逻辑前。 | 记录每次尝试的清除顺序、数据库提交或回滚、回源和通知次数。若采用新的缓存一致性策略，单独列出预期差异。 |
| 重复属性、排序、异常短路 | [组合切面测试](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/tests/ProxyTraitTest.php#L143-L164) 断言类和注解两种匹配并存。[属性注入测试](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/tests/InjectTest.php#L69-L138) 中部分涉及 PHPDoc 的用例显式跳过。 | 用事件序列核对同优先级、重复命中、跳过原方法、异常返回和重试次数。跳过的上游用例不能算已证实的兼容承诺。 |
| 启动未完成即收到请求，退出时有在途请求 | [协调器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/coordinator/src/Coordinator.php#L34-L63) 用通道关闭唤醒等待者。 | 就绪前不得执行业务，停机期间拒绝新流量、在预算内完成已接任务，超时有可观测结果。 |

**对立项的影响。** 建议只为具有明确调用边界的装配、路由和方法包装做最小验证。若一个现有 Go 框架加手写构造函数已能通过上述测试，验证重点就转向生成工具能否减少重复维护和漏接。若必须不改调用点就覆盖第三方实现、内部自调用和动态规则，先单独评估源码改写的构建、调试和升级代价，暂缓把这种兼容承诺写进首版。

## 三、运行时行为与迁移风险

以“提交一笔房源咨询、写入数据库、异步发通知”为例。框架要能回答三个问题。并发查询中途失败，能否保留其他结果？内层事务成功、外层回滚，通知会不会发出去？消费者在发送成功后超时，重放是否会让用户收到两次通知？

下文依据 v3.2.9 源码、官方测试断言和线上文档静态核对。文中的验收场景均待执行。线上 [协程](https://hyperf.wiki/3.1/#/zh-cn/coroutine)、[数据库](https://hyperf.wiki/3.1/#/zh-cn/db/quick-start)、[数据库事件](https://hyperf.wiki/3.1/#/zh-cn/db/event)、[异步队列](https://hyperf.wiki/3.1/#/zh-cn/async-queue)、[事件](https://hyperf.wiki/3.1/#/zh-cn/event)、[进程](https://hyperf.wiki/3.1/#/zh-cn/process)、[信号](https://hyperf.wiki/3.1/#/zh-cn/signal) 这七份中文正文在本次抓取时均与固定版本仓库文档逐字节一致。

### 协程上下文与并行结果

[Coroutine::create 与 fork](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/coroutine/src/Coroutine.php#L76-L105) 行为不同。前者没有主动复制父上下文，后者调用 [Context::copy](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/context/src/Context.php#L90-L111)。传空键列表时复制全部键，指定键时替换子协程原有数据。对象仍共享引用，[官方测试](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/context/tests/ContextTest.php#L77-L113) 明确断言子协程修改对象后父协程能看到变化。因此，父协程已取过数据库连接时，全量复制也可能把连接对象带给子协程。

Go 端应显式传递 [context.Context](https://pkg.go.dev/context)，让请求内的任务接收取消信号。只传播追踪信息等必要元数据，事务、连接和可变业务对象分别传参。离线任务由消费者建立自己的超时和生命周期。依赖共享对象回写的代码需要改成显式返回结果。

[Parallel::wait](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/coroutine/src/Parallel.php#L37-L85) 等待所有任务结束，默认发生异常时仍可从异常中取到成功结果及按键汇总的错误。[官方用例](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/coroutine/tests/ParallelTest.php#L191-L263) 还检查结果顺序。直接改用 [errgroup.WithContext](https://pkg.go.dev/golang.org/x/sync/errgroup#WithContext) 会在首个错误时取消派生上下文，且 Wait 仅返回首个错误。另一个差异是 Hyperf 的并发度 0 表示不限，而 [SetLimit(0)](https://pkg.go.dev/golang.org/x/sync/errgroup#Group.SetLimit) 会阻止新任务启动。建议提供“收齐结果”和“出错取消”两种策略，兼容模式按输入序号收集结果。

### 事务边界、连接池与读写分离

| 现有行为 | Go 设计及验证重点 |
|---|---|
| [连接解析器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/db-connection/src/ConnectionResolver.php#L41-L71) 在协程内按连接名缓存连接并注册延迟归还。[释放逻辑](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/db-connection/src/Connection.php#L107-L130) 重置写标记，并尝试回滚遗留事务。[连接池](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/pool/src/Pool.php#L153-L171) 达到上限后限时等待。 | 普通查询复用 [sql.DB](https://pkg.go.dev/database/sql#DB)，按事务传递 sql.Tx，依赖会话状态时显式申请 sql.Conn。限制总连接数并追踪等待时间。池上限设为 1 时，事务内误调全局 DB 的路径应能被超时测试发现。[Go 事务指南](https://go.dev/doc/database/execute-transactions) |
| [读库选择](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Connection.php#L680-L695) 在事务中强制走写库。开启 sticky 且本连接标记已写入时，后续读取继续走写库。[测试](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/db-connection/tests/ConnectionTest.php#L162-L196) 验证下一协程恢复读库。 | 将写后读标记保留在本次操作内。验收时人为设置主从延迟，检查保存后立即查询和下一次独立请求分别命中哪台数据库。 |
| [事务切面](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/db-connection/src/Aspect/TransactionAspect.php#L28-L38) 把连接名和尝试次数转交给事务实现。[事务实现](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Concerns/ManagesTransactions.php#L137-L188) 按数据库方言决定是否使用保存点，嵌套死锁向外传递。[事务内断线](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Connection.php#L1223-L1249) 不自动重放单条 SQL。 | 首版可显式拒绝未支持的嵌套，或为选定数据库实现并测试保存点。只在已判定可重试时重跑完整事务。对提交结果不确定的情况，用业务唯一键查证后再决定是否重试。 |

最容易误判的是提交事件。[文档](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/db/event.md#L9-L15) 将 TransactionCommitted 描述为事务提交后触发。但 [commit 方法](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Concerns/ManagesTransactions.php#L75-L84) 仅在最外层调用 PDO 提交，每层都会尝试[派发提交事件](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Connection.php#L1270-L1287)。内层成功后，外层仍可能回滚。若业务直接在监听器发通知，可能出现“咨询已回滚，短信已发出”。

建议保留事务层级事件供诊断，可靠通知采用事务发件箱（outbox）。咨询记录和待发事件写进同一事务，提交后由独立任务投递，消费端按业务键去重。必须同时测试外层回滚、提交后投递前退出、下游已成功但确认丢失三种情况。外部通知服务若不支持幂等键或结果查询，仍需明确重复发送风险和对账方式。

### Redis 异步队列的跨语言边界

[官方说明](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/async-queue.md#L1-L15) 没有承诺严格持久性或完备确认机制。这里的结论仅覆盖 hyperf/async-queue 默认 Redis 驱动，不外推至 AMQP 或 Kafka。

1. 消息格式涉及运维工具。[默认打包器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/Driver/Driver.php#L44-L53) 使用 [PHP 序列化](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/codec/src/Packer/PhpSerializerPacker.php#L17-L27)，[消息体](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/JobMessage.php#L26-L49) 包含任务对象和重试计数。[注解任务](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/AnnotationJob.php#L23-L50) 还依赖 PHP 类名、方法及容器。[按任务选择性重载的命令](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/Command/DynamicReloadMessageCommand.php#L76-L97) 直接反序列化，替换打包器无法覆盖整条链路。
2. 超时可能发生在实际执行前。[RedisDriver](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/Driver/RedisDriver.php#L78-L98) 先 BRPOP，再 ZADD 登记处理期限，两步之间存在进程中断窗口。登记后，[消费循环](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/Driver/Driver.php#L65-L80) 才去[等待并发名额](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/coroutine/src/Concurrent.php#L69-L88)。并发已满时，排队时间会消耗处理期限。过期任务由后续轮询移入 timeout，原处理器仍可能成功。[自动重载](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/async-queue.md#L461-L488) 需要单独开启，且依赖幂等。
3. 相同内容未必代表同一业务事件。[延迟任务](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/async-queue.md#L597-L603) 使用序列化数据作为有序集合成员，相同字节会覆盖。改用独立消息 ID 后，两次合法咨询都应保留，同一通知重放仍须去重。消息 ID、业务幂等键和重试次数要分别定义。
4. 迁移应读取最终配置。[文档表格](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/async-queue.md#L17-L28) 的自动消费开关为关、超时和重试间隔分别为 2 秒和 5 秒。[发布模板](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/publish/async_queue.php#L14-L29) 开启自动消费，使用同样的时间值。若省略配置键，[消费进程注册](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/ConsumerManager.php#L27-L38) 默认关闭，[驱动代码](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/src/Driver/RedisDriver.php#L46-L55) 则回退到 5 秒和 10 秒。

迁移时保留 PHP 消费者处理旧通道中的待执行、延迟、处理中、超时和失败任务。新通道按版本定义消息格式和处理器，先验证解析与回放，再按业务键分流。回退时停止向新通道投递，保留新消费者清理在途任务，禁止两个消费者同时触发同一外部通知。可复用的上游断言见[即时与延迟投递](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/tests/RedisDriverTest.php#L45-L70)、[并发配置](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/tests/DriverTest.php#L40-L54)和[超时重载](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/async-queue/tests/ListenerTest.php#L35-L47)。

### 事件顺序与停机

[监听器匹配](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/event/src/ListenerProvider.php#L35-L56) 支持父类或接口，优先级高的先处理，[同级按加入顺序](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/stdlib/src/SplPriorityQueue.php#L30-L49)。[分发器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/event/src/EventDispatcher.php#L34-L44) 依次传递同一对象，在监听器执行后判断是否停止，异常会传回调用方。Go 端保留同步分发，按显式类型或接口注册，测试优先级、同级顺序、停止传播和异常中断。可对照[官方断言](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/event/tests/EventDispatcherTest.php#L74-L110)。

[自定义进程](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/process/src/AbstractProcess.php#L73-L150) 在普通服务和协程服务下有不同的启动与退出路径。[进程信号处理器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/process/src/Handler/ProcessStopHandler.php#L20-L30) 修改运行标志，[协程服务处理器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/signal/src/Handler/CoroutineServerStopHandler.php#L31-L43) 还会通知等待退出的协程。运行标志只能说明消费循环将停止，当前阻塞领取和在途任务需分别验证。

Go 端用 [signal.NotifyContext](https://pkg.go.dev/os/signal#NotifyContext) 接收停机信号，先撤销就绪状态、停止接单和领取新任务，再以独立的宽限期限等待在途工作，最后关闭连接池。HTTP 的 [Server.Shutdown](https://pkg.go.dev/net/http#Server.Shutdown) 不负责后台消费者，也不等待已接管的 WebSocket。验收要在空队列阻塞、正在处理、已写库未确认三个时间点分别发出 SIGTERM，记录退出时长、剩余任务归属、重启后重复副作用和连接释放结果。

## 四、Go 框架对照与差异化判断

**优先用 GoFrame 对照开发体验，用 Kratos 对照微服务架构。** GoFrame 已有元数据路由、接口生成与组件管理，Kratos 已有契约驱动的传输层与分层装配。若自研只提供自动路由、依赖注入和 HTTP 中间件，尚缺乏单独维护一套框架的充分理由。最值得验证的需求是让 HTTP、异步消费、定时任务调用同一业务方法时，复用一套可追踪、可测试的拦截规则，并能在构建时发现漏装配。

本轮抽查八个发布标签的关键实现，并用各项目官方文档核对典型用法。表中版本链接固定到具体提交。文档和 CLI 可能独立发布，结论仅覆盖列出的代码路径。没有运行八套框架，也没有据此推断吞吐或研发效率排名。

### 八个参照分别解决什么问题

| 框架与源码 | 声明入口与依赖装配 | 拦截与上下文边界 | 对 Go 版 Hyperf 的取舍 |
| --- | --- | --- | --- |
| [GoFrame v2.10.7](https://github.com/gogf/gf/blob/348c2165ee2799caffeb610b37c82bef1616e96f/net/ghttp/ghttp_server_router_group.go#L160-L187) | [规范路由](https://goframe.org/docs/web/router-registering-strict-router-usage)用请求结构体的 `g.Meta` 标签声明路径和方法，分组显式 `Bind` 控制器。[gf gen service](https://goframe.org/docs/cli/gen-service) 从业务实现生成接口及注册文件。 | 规范方法接收 `context.Context`。分组中间件覆盖进入该组的请求。服务注册受目录及命名约定约束。 | 首选开发体验对照。重点比较新增接口和更换仓储时的手写改动量，以及错误定位能否更早。 |
| [Kratos v3.0.0](https://github.com/go-kratos/kratos/blob/668db92c2c001e9552594ba5a8aede8456af6d7e/transport/http/server.go#L200-L207) | [官方模板](https://go-kratos.dev/docs/intro/layout/)从 Protobuf 生成 HTTP、gRPC 代码，用 [Wire 组装各层构造函数](https://github.com/go-kratos/kratos-layout/blob/59ad406328acba9a70c9e7f426720a75a89a6b9f/cmd/server/wire.go#L22-L23)。 | HTTP 服务按服务或操作名选择中间件。[Handler](https://github.com/go-kratos/kratos/blob/v3.0.0/middleware/middleware.go#L7-L22) 接收标准上下文，进程内直接调用仓储不会经过 HTTP 选择器。 | 首选微服务对照。可复用传输和生命周期。模板所用 [Google Wire 已归档](https://github.com/google/wire)，单独评估生成工具和显式装配的维护成本。 |
| [Goravel v1.19.0](https://github.com/goravel/framework/blob/3aaed50b8ab74bffd5ba7d8ef0755859f2bd81a1/contracts/foundation/application.go#L140-L155) | [容器](https://www.goravel.dev/architecture-concepts/service-container.html)支持 Bind、Singleton、Make，按键注册工厂与实例。[Artisan](https://www.goravel.dev/the-basics/controllers.html) 生成控制器。 | [路由](https://github.com/goravel/framework/blob/v1.19.0/contracts/route/route.go#L75-L99)提供显式注册、资源路由和中间件。[HTTP Context](https://github.com/goravel/framework/blob/v1.19.0/contracts/http/context.go#L27-L39) 嵌入标准上下文。 | 作为 PHP 开发者的容器体验对照。比较运行时按键解析与构建期类型校验各自在替换实现、排查缺失依赖上的成本。 |
| [go-zero v1.11.0](https://github.com/zeromicro/go-zero/blob/1450dba7ae24174a83f0175a77a1106a88911660/tools/goctl/api/gogen/handler.tpl#L14-L27) | [goctl](https://go-zero.dev/guides/quickstart/api-service/) 从 `.api` 生成服务。[Logic 模板](https://github.com/zeromicro/go-zero/blob/v1.11.0/tools/goctl/api/gogen/logic.tpl#L10-L23)分开传入服务依赖 `ServiceContext` 与请求 `r.Context()`。 | [HTTP 中间件](https://go-zero.dev/guides/http/server/middleware/)可全局启用或在契约中绑定到指定路由。 | 借鉴可重复生成和依赖分层。仅为省略路由注册而另建一套接口描述语言，收益有限。 |
| [Hertz v0.10.6](https://github.com/cloudwego/hertz/blob/1caa6899be306dc864443715aaca6a4a49218feb/pkg/app/context.go#L342-L346) | [hz](https://github.com/cloudwego/hertz/blob/v0.10.6/cmd/hz/README.md#L10-L34) 可从 Thrift 或 Protobuf 生成路由、处理器和模型，也可显式注册。业务依赖可用构造函数传入处理器。 | [分组中间件](https://github.com/cloudwego/hertz/blob/v0.10.6/pkg/route/routergroup.go#L88-L96)和处理器使用[两种上下文](https://www.cloudwego.io/docs/hertz/faq/)，请求对象会回收，跨异步边界只能保留安全副本或必要值。 | 可选 HTTP 适配器。将协议对象留在接入层，避免在业务方法签名中绑定 Hertz。 |
| [Kitex v0.16.4](https://github.com/cloudwego/kitex/blob/9af8f84781dc2d79e377281cb5a279430005b8c0/pkg/endpoint/endpoint.go#L21-L46) | [kitex 工具](https://www.cloudwego.io/docs/kitex/getting-started/tutorial/)基于 IDL 生成模型和 RPC 存根，`-service` 可生成服务骨架。服务端挂载已装配的实现。 | [WithMiddleware](https://github.com/cloudwego/kitex/blob/v0.16.4/server/option.go#L94-L111) 包装 RPC Endpoint，携带 `context.Context`。直接调用本地实现不走 RPC 链。 | 有明确 RPC 需求再做协议适配。不能仅凭两边都支持 RPC 推断与存量 Hyperf 服务互通。 |
| [Gin v1.12.0](https://github.com/gin-gonic/gin/blob/73726dc606796a025971fe451f0aa6f1b9b847f6/routergroup.go#L64-L119) | 以显式路由为基线。[官方依赖注入示例](https://gin-gonic.com/en/docs/middleware/dependency-injection/)展示闭包、处理器结构体及按请求注入等用法。 | `Use` 与 `Next` 控制路由链。[Done 转发受 ContextWithFallback 影响](https://github.com/gin-gonic/gin/blob/v1.12.0/context.go#L1433-L1463)。业务层宜接收 `c.Request.Context()`，异步只读访问框架数据须遵守[复制约束](https://gin-gonic.com/en/docs/middleware/goroutines-inside-a-middleware/)。 | 提供最少封装的手写基线，判断框架节省的业务代码能否抵消新增的生成、调试和升级工作。 |
| [Fiber v3.8.0](https://github.com/gofiber/fiber/blob/21e75bb1ddac05b2b0988fd5edb44af001d14ca5/ctx.go#L224-L269) | 通过应用方法注册路由。[Services](https://docs.gofiber.io/api/services/) 管理外部依赖的启停。 | 默认 `Ctx.Done()` 固定返回 nil，`c.Context()` 未设置时回退到后台上下文。需[显式传播取消和超时](https://docs.gofiber.io/guide/go-context/)。 | 作为上下文适配的反例。只检查接口签名会漏掉超时后下游仍在执行的风险。 |

### 用一个业务方法判断自研价值

以“提交房源咨询”为例，HTTP 请求和消息补偿都会进入 `LeadService.Submit(ctx, cmd)`，两条入口需要同样的审计规则。假设只在 HTTP 路由上挂审计，消息入口就会漏记。若把审计放在共享服务的装饰器上，两条路径都能经过该规则，前提是依赖装配始终发放装饰后的对象。

| 同一开发任务 | 成熟方案的做法 | 自研工具需要证明的增量价值 |
| --- | --- | --- |
| 新增咨询接口 | GoFrame 用请求标签和控制器绑定，Kratos 用 Protobuf 与生成器 | 重复路由、遗漏绑定能在构建时定位到声明位置。比较手写改动、生成动作和报错位置。 |
| 用测试仓储替换真实数据库 | Kratos 在业务层声明[仓储接口](https://github.com/go-kratos/kratos-layout/blob/59ad406328acba9a70c9e7f426720a75a89a6b9f/internal/biz/todo.go#L49-L55)，Goravel 可重新装配容器 | 两个测试可并行使用不同实现，无全局污染。漏绑或重复绑定能输出完整依赖路径。 |
| 为业务方法增加审计 | HTTP 与消息入口共用同一个装饰器，独立验证直接调用原对象及接收者内部调用 | 每次实际调用恰有一组审计记录。绕过代理的路径能被工具发现或被明确列为不支持。业务幂等单独验证。 |
| 追踪一次下游超时 | 从请求显式传入标准上下文，异步任务使用独立生命周期并保留关联标识 | 能用测试证明请求超时后依赖停止工作、资源归还，后台任务也不持有已回收的请求对象。 |

### 在现有框架上补充工具

中间件、依赖装饰和编译期插桩作用在三个不同位置。上表所列传输中间件仅证明可拦截对应入口，不能推导出对任意 Go 方法的透明拦截能力。已有组件可先组合验证。

- [GoWrap](https://github.com/hexdigest/gowrap) 可按 Go 接口生成装饰器，[Fx Decorate](https://github.com/uber-go/fx/blob/master/decorate.go) 能在依赖图中替换或包装对象。原对象在自身方法中通过接收者直接调用另一方法时，外部包装器不会自动介入。两者属于备选机制，尚未验证组合。
- [Orchestrion](https://github.com/DataDog/orchestrion) 证明可在 Go 编译阶段插入观测代码。若需求扩大到接收者内部调用或第三方代码，需要另测构建链、调试行号、版本兼容和维护成本，不能据此承诺 Hyperf 式通用 AOP。

**建议进入第二轮的范围**是一个可脱离 HTTP 框架运行的服务装配与拦截原型。对照组也应允许使用成熟装饰器和生成工具。如果两条入口通过普通构造函数和单个装饰器即可满足要求，且新增工具未减少漏配或排错时间，建议交付脚手架与实践示例，停止扩张框架内核。

### 复用前的许可核对

抽查以上各版本仓库根目录的 LICENSE，[Kratos](https://github.com/go-kratos/kratos/blob/v3.0.0/LICENSE)、[go-zero](https://github.com/zeromicro/go-zero/blob/v1.11.0/LICENSE)、[Gin](https://github.com/gin-gonic/gin/blob/v1.12.0/LICENSE)、[GoFrame](https://github.com/gogf/gf/blob/v2.10.7/LICENSE)、[Fiber](https://github.com/gofiber/fiber/blob/v3.8.0/LICENSE)、[Goravel](https://github.com/goravel/framework/blob/v1.19.0/LICENSE) 标记为 MIT，[Hertz](https://github.com/cloudwego/hertz/blob/v0.10.6/LICENSE)、[Kitex](https://github.com/cloudwego/kitex/blob/v0.16.4/LICENSE) 标记为 Apache-2.0。此处只登记主仓库标识，独立 CLI、模板、生成物和传递依赖需在选型后分别核对。

## 五、现有生态能否降低投入

### 官方独立仓库与跨语言协作

本次用 [Hyperf 组织公开仓库](https://github.com/orgs/hyperf/repositories) 列表与组件目录做名称比对。在抓取的 188 个唯一仓库中，108 个名称与主仓包对应，剩余 80 个作为索引单列。这里包含主仓、项目骨架、镜像、孵化项目和工具，不把它们算作 80 个新增框架组件。只对下列代表性项目检查复用路径。

| 资产 | 源码和实际边界 | 本轮判断 |
| --- | --- | --- |
| [engine](https://github.com/hyperf/engine/tree/de0d5f211013c5bb6c4d0374dc4cdc410242247a) 与 [engine-contract](https://github.com/hyperf/engine-contract/tree/f4259625f1f6ce9119e20f5798e12b27bf20456b) | 主仓有 31 个包直接要求 hyperf/engine。它不在 108 项之内。Go 的 goroutine、channel 和进程模型能接管部分职责 | 按阻塞、取消、资源所有权及关闭行为列契约，避免另造 Swoole API |
| [GoTask](https://github.com/hyperf/gotask/tree/fc4cc32c4f2e6414b2decb5a7c1ffe359f553599) | 让 PHP 通过进程间通信调用 Go 辅助进程 | 若目标是卸载特定重任务，先比较进程通信、崩溃恢复、部署成本。当前运行时和版本兼容性仍待实测 |
| [roc](https://github.com/hyperf/roc/tree/d9663362c3405f696e08805b2619624888458373) 与 [roc-generator](https://github.com/hyperf/roc-generator/tree/29c4f695a4dc733aab4f719f2605d5149271b00f) | 前者提供 Go 多路复用实现，后者含 PHP 与 Go 生成目录 | 若确实依赖 multiplex，先用历史报文做双向契约测试。未采用该协议的团队可以跳过 |
| [go-cache](https://github.com/hyperf/go-cache/tree/768ee665fbcf123ade4cd2bcc26db1b04e2db9e8)、[go-priority-queue](https://github.com/hyperf/go-priority-queue/tree/c76432480b72fffaa6fa82f450d66a48acf2393e)、[go-stringable](https://github.com/hyperf/go-stringable/tree/5b817e95d588d0926c1c7dc7057926437d8ed4d7) | 缓存仓库示例包含泛型缓存、JSON 编码与 go-zero 驱动。另两个项目分别覆盖队列和字符串处理 | 逐项对比标准库与维护成本。缓存客户端不能自动补齐 Cacheable 和 CacheEvict 的方法行为 |

**一个可直接落成契约测试的差异。** [PHP 端注册](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/rpc-multiplex/src/Listener/RegisterProtocolListener.php#L42-L58) 区分 JSON 与 PHP 序列化两种模式。[PHP DataFormatter](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/rpc-multiplex/src/DataFormatter.php#L34-L93) 发送 id、path、data、extra、context，错误还可以携带 error.data。[roc 的 Go 结构体](https://github.com/hyperf/roc/blob/d9663362c3405f696e08805b2619624888458373/formatter/json_rpc.go#L11-L38) 的通用请求没有 extra，错误结构只声明 code 和 message。常规 JSON 解码到这些结构体时，未声明字段可能丢失。若现有服务使用这些字段承载业务元数据、诊断信息或异常类型，先验证保留策略。还需核对 [帧头与通道 ID](https://github.com/hyperf/roc/blob/d9663362c3405f696e08805b2619624888458373/packer.go)、空值与空数组、心跳、并发乱序、未知路径及超时后的迟到响应。协议是否能互通仍待运行验证。

### FriendsOfHyperf 扩展能否平移

抽样 [friendsofhyperf/components](https://github.com/friendsofhyperf/components/tree/7e6ae9717796c548d1415c771c91dcc876ca5272) 的两个场景，用来检验扩展设计。它们代表两种不同的迁移成本，不能外推为所有社区插件的使用分布。

- [Lock 的提供者](https://github.com/friendsofhyperf/components/blob/7e6ae9717796c548d1415c771c91dcc876ca5272/src/lock/src/ConfigProvider.php) 同时注册属性处理监听器与两个切面。[BlockableAspect](https://github.com/friendsofhyperf/components/blob/7e6ae9717796c548d1415c771c91dcc876ca5272/src/lock/src/Annotation/BlockableAspect.php#L26-L45) 从方法元数据和调用参数生成键，再用指定驱动、TTL 和阻塞时间执行原方法。Go 可以通过业务接口装饰器实现。应优先核对相同参数是否生成同一个键，特别是 PHP、Go 同时写入时。只有两端使用同一个锁空间，迁移期间的互斥才有意义。
- [Sentry 的异步追踪](https://github.com/friendsofhyperf/components/blob/7e6ae9717796c548d1415c771c91dcc876ca5272/src/sentry/src/Tracing/Aspect/AsyncQueueJobMessageAspect.php#L36-L85) 依赖 Driver 的 push 及 JobMessage 序列化、反序列化等多个内部方法。Go 若仅提供 HTTP 中间件就会失去消息关联。建议稳定开放生产、编码、消费、确认、重试和失败事件，传递受控的追踪字段，减少插件对客户端私有实现的依赖。

### 近期维护记录给出的回归样例

| 来源 | 已发生的行为差异 | Go 迁移应留下的测试 |
| --- | --- | --- |
| [PR 7806](https://github.com/hyperf/hyperf/pull/7806) 和 [缓存切面](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/cache/src/Aspect/CacheEvictAspect.php#L32-L56) | 同一方法可声明多次失效，先按顺序清缓存，再进入后续逻辑 | 第二条删除抛错时，原方法不执行，第一条删除不会自动回滚 |
| [PR 7856](https://github.com/hyperf/hyperf/pull/7856) 和 [Redis 连接归还](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/redis/src/RedisConnection.php#L199-L216) | 客户端选择数据库和连接复用可能相互影响 | 交替访问库 0 和非零库，故障恢复后下一请求仍访问正确库 |
| [Issue 7860](https://github.com/hyperf/hyperf/issues/7860) 和 [gRPC 客户端](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/grpc-client/src/BaseClient.php#L187-L205) | 同一协程的不同客户端曾共享选路索引 | 同一请求交替使用不同连接数的客户端，各自观察选路和重连 |
| [PR 7873](https://github.com/hyperf/hyperf/pull/7873) 和 [变更记录](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/CHANGELOG-3.2.md#L14-L16) | 上一次通道超时状态会影响后一次读取的判断 | 依次注入超时、合法零值、正常数据、关闭，分别断言值与状态 |

## 六、108 项迁移取舍

将“何时验证”和“怎么处理”分开。例如 Redis 客户端可以复用，缓存失效顺序仍是首批要验证的行为。P0 覆盖的八个包是八个行为来源，不意味着要发布八个 Go 包。

| 建议顺序 | 数量 | 用途 |
| --- | ---: | --- |
| P0 | 8 | config、di、code-parser、context、db-connection、cache、async-queue、testing。用一个端到端样例验证核心假设 |
| P1 | 31 | 服务跑通所需的基础集成。仅采用样例确实用到的子集，如 HTTP、日志、数据库和错误处理 |
| P2 | 55 | 依据真实业务选择的协议、客户端、治理和平台扩展。若试点系统依赖某一专有协议，其兼容测试应提前 |
| P3 | 14 | 暂缓 PHP 专属工具、动态语法和无明确需求的功能，遇到实际调用点再评估 |

| 主要处理方式 | 数量 | 含义 |
| --- | ---: | --- |
| Go 原生 | 21 | 使用语言与标准库，如信号处理、切片、HTTP 消息和显式参数传递 |
| 复用现有库 | 44 | 先用框架或 SDK，保留针对业务的契约测试 |
| 适配 | 21 | 需要自有接口或转换层，现有库负责底层能力 |
| 改写 | 11 | 现有语义随运行模型变化，重新定义消息、代理或执行流程 |
| 自研候选 | 2 | config 的模块声明与覆盖诊断，di 的类型装配和漏接检查。两项可以合为同一个工具 |
| 省略 | 9 | 暂不提供兼容层，必要时由调用方显式替换 |

65 项被建议优先用原生方式或既有库解决，只表示候选方向。它们占包数约 60.2%，不能视为节省 60.2% 工作量。另有 32 项需要适配或改写，不能把“2 个自研候选”理解为只有两个包需要编写代码。

**工作量口径。** CSV 中按一名熟悉 Go 和对应组件的工程师、已有可用基础设施、一个代表用例和一个异常分支粗分。XS 为 0.5–1 人日，S 为 2–4，M 为 5–10，L 为 11–20，XL 为 21–40。较大的档位包含生成代码或多进程、协议联调，省略项估计的是遇到真实使用点后完成代表性替换的成本。所有区间均为低置信度的规划假设，缺少时间记录，未包含兼容全部 API、文档、跨平台测试、服务迁移和长期维护。多个包共享同一实现，区间不可相加。正式预算须在原型阶段记录工时后重估。

## 七、路线选择与第二轮边界

| 路线 | 行为与开发体验 | 投入及维护 | 何时选择 |
| --- | --- | --- | --- |
| A　延续 PHP Hyperf | 现有插件及方法行为保留最多。用现有服务作为正确性和性能基线 | 无全量迁移，继续承担 PHP 和运行引擎升级 | 存量系统的默认选择。若只有个别任务超出资源预算，先隔离和测量该任务 |
| B　直接使用成熟 Go 框架 | 路由、契约生成、RPC 可快速复用。用构造函数和手写装饰器处理关键业务边界 | 承担业务转换与组件集成，框架演进主要交给上游 | 新服务的默认对照。若能稳定通过全部关键场景，优先采用 |
| C　增加可独立接入的 Hyperf 工具 | 目标是让装配结果可核查，生成可读代码，在不同入口发现遗漏的规则 | 在 B 之上增加生成器、诊断、版本兼容和文档成本 | 仅当对照测试证明有额外收益，才扩展到框架核心 |
| D　完整重写 | 还要解释 PHP 语言特性、插件和队列格式的兼容边界，仍无法保证源码直接运行 | 需要持续跟进多个驱动、生成器、协议与上游变化 | 目前暂缓。需先证明存在多个团队共同需要且 B、C 无法满足的能力 |

### 建议的第二轮实验，不计入本轮实测

统一用合成数据提交房源咨询。对照组包含 PHP Hyperf、GoFrame 加普通构造函数与装饰器、相同 GoFrame 宿主加候选工具。若应用实际基于 Kratos，再把同一工具接到 Kratos 上，验证业务包能否保持不变。B、C 共享驱动、SQL、消息格式和中间件，避免把语言切换、换驱动或缓存策略的收益记到生成器名下。

| 实验 | 要刻意制造的问题 | 通过条件 |
| --- | --- | --- |
| 装配诊断 | 缺失实现、两个实现冲突、依赖环、陈旧生成文件 | 构建或启动时定位声明位置和依赖路径，生成两次没有额外差异 |
| 调用覆盖 | HTTP、消费者、定时任务三种入口，再加入直接取原对象和内部自调用 | 受支持路径每次应触发的规则只执行一次。不能覆盖的路径给出诊断或改为显式边界，禁止静默漏掉事务 |
| 一致性 | 第二次写入失败、内层提交后外层回滚、提交成功后投递前退出 | 回滚时无已提交咨询和通知。提交成功后待发记录可恢复，重放遵守业务幂等约束 |
| 并发与退出 | 两个身份并发、下游超时、领取后中断、正在发送时终止 | 无租户串用。任务归属、连接归还和迟到结果可解释，未确认消息有补偿记录 |
| 工程收益 | 新增接口、替换依赖、增加审计、追踪失败，交换执行顺序 | 保存手写改动、生成动作、构建时长、漏配检出、从失败到修复的耗时和原始记录。单个作者的演示不外推到团队 |
| 性能与资源 | 轻量路由和含事务、异步消费的链路分别运行 | 基于同资源与相同错误预算，比较尾延迟、吞吐、常驻内存、CPU、积压和端到端耗时，至少三轮。验收阈值按实际服务目标确定 |

**继续条件。** 首先通过上述正确性用例。然后，候选工具需在相同业务代码下稳定发现普通方案漏掉的关键错误，或让多个开发任务的维护与排错成本可重复地下降。若成熟工具已能同样发现问题，优先提交扩展和范例给现有生态。

**收缩或停止条件。** 若自研只能减少几行构造函数，交付模板即可。若附加价值集中在 PHP 与 Go 的队列或 RPC 互通，收缩为协议适配包。若必须依赖不可控的全局源码改写才可能满足要求，暂停通用兼容承诺。只有在多个独立服务验证相同需求、明确维护责任并核算三年成本后，才重新评审完整框架。

本轮没有立项预算、性能排名或生产迁移承诺。尚缺的关键输入是实际服务依赖清单、业务切面命中方式、历史消息样本、现有 SLO 和团队维护工时。这些信息决定是否值得从工具升级为框架。
