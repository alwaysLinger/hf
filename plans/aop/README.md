# PR #5 编译期 AOP 分阶段实施计划

基线为 PR #5 的 `090a0df`，主线为 `c3fa072`。范围为[规划分支](https://github.com/alwaysLinger/hf/tree/feat/compile-time-aop-todo/plans/aop)的五项新特性及四项工程优化。保留旧 weaving 及已有 API，默认构建不写业务源码。各阶段只更新 PR 来源分支，分别提交。每阶段先补用例，验证通过后进入下一阶段。

| 阶段 | 交付 | 验收条件 |
| --- | --- | --- |
| [x] 1 (fd2b12c) 目标选择 | Match.Exclude、查询来源 | 先排除再验签，独立绑定不受影响，无效和排空规则报错 |
| [x] 2 (0741dce) 结果控制 | Value、SetValue、Return、Error、SetError、ClearError | 单值类型、同步访问和末尾 error 静态检查，验证短路、清错、结果完整性和 Point 过期 |
| [x] 3 (7cdf43a) 结构体注解 | Annotate、Tag、Annotation、静态和动态参数 | 复用前两阶段绑定逻辑，验证显式覆盖批量、同级冲突、跨包私有切面、增量缓存和查询 |
| [x] 4 (ed05e49) 模板 | hf aop gen | 从实际签名生成 Before、Guard、Around、Point，验证预览、拒绝覆盖、编译与执行 |
| [x] 5 注释快照 | hf aop sync、过期检查和清理 | 复用最终包装代码，验证多目标、重复执行不改时间、清理还原、扫描器共存和默认构建无写入 |
| [x] 6 防漏织入 | 显式强制绑定 | 原生构建产物启动和测试失败，织入运行成功 |
| [x] 7 外部模块 | 本地 replace 的缓存失效 | 修改外部 Point 读取字段后增量重建，无需清缓存 |
| [x] 8 性能 | 基准对照与降低分配 | 七次 benchmem、逃逸分析，验证并发、错误、短路和过期语义 |
| [ ] 9 泛型方法 | 最低工具链和 API 兼容性评估 | 验证 Go 1.26 支持边界，达到最低版本前不引入不兼容语法 |

## 验证和边界

- 在 Go 1.26 下运行 `GOWORK=off go test -race -count=1 ./src/aop ./src/internal/aop`，针对 CLI 和装配扫描增补集成测试。每次公开接口变化同步核对 `plans/api.txt`。
- 收尾复查 CLI、编译器、旧织入回归、文档链接和独立消费项目。按实际执行记录结果，跨版本结论以对应提交的 CI 为准。
- 原生 go build 不织入的限制仍然存在。此次不迁移已有应用，不替换旧引擎。
- 每阶段可按提交逆序回退。回退前先清理生成快照，保留手写业务文件和自定义模板。

### 外部模块缓存验证

`TestAOPExternalPointStamp` 在独立模块中 replace 本地切面包。仅修改被优化掉的分支内 Arg 的字段名，旧实现第二次构建错误地成功。加入基于编译输入的私有零大小标记后，第二次构建报告 missing parameter。外部包仅加缓存标记，不对其业务目标执行织入。

### 性能基准

Linux amd64，AMD EPYC 9V74，Go 1.26.0。用同一份 `src/fixtures/aopbench` 比较 e935399 与本阶段，分别编译 hf 后执行以下命令。每组报告七次中位数，短时采样耗时受共享机器负载影响。

```sh
hf go test -run '^$' -bench . -benchmem -benchtime=150ms -count=7 -cpu=1 ./src/fixtures/aopbench
hf go test -gcflags='github.com/hyperf/hf/src/fixtures/aopbench=-m=2' -run '^$' ./src/fixtures/aopbench
```

| 场景 | ns/op 前后 | B/op 前后 | allocs/op 前后 |
| --- | --- | --- | --- |
| Direct | 1.523 → 1.579 | 0 → 0 | 0 → 0 |
| Before | 1.680 → 1.632 | 0 → 0 | 0 → 0 |
| Typed | 5.602 → 5.609 | 0 → 0 | 0 → 0 |
| Point | 119.2 → 103.0 | 216 → 184 | 3 → 2 |
| Match，128 字节值接收者 | 176.8 → 121.7 | 480 → 320 | 4 → 2 |
| Options，读参数和结果 | 239.3 → 223.1 | 568 → 408 | 6 → 4 |

逃逸报告中未读取的 hf_recv 不再装箱。外层 PointFrame 与业务结果共同分配，元数据按目标静态生成。仍有闭包和结果帧逃逸，不复用已过期的 Point。单次独立消费项目构建观察采用同一 hf、临时 GOCACHE 和单个 Match 绑定，空缓存 17.594 秒、热缓存 0.374 秒、修改目标函数返回常量后 1.067 秒。这些构建时间仅用于确认路径可执行。
