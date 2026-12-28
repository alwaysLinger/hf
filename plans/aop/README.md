# PR #5 编译期 AOP 分阶段实施计划

基线为 PR #5 的 `090a0df`，主线为 `c3fa072`。范围为[规划分支](https://github.com/alwaysLinger/hf/tree/feat/compile-time-aop-todo/plans/aop)的五项新特性。保留旧 weaving 及已有 API，默认构建不写业务源码。各阶段只更新 PR 来源分支，分别提交。每阶段先补用例，验证通过后进入下一阶段。

| 阶段 | 交付 | 验收条件 |
| --- | --- | --- |
| 1 目标选择 | Match.Exclude、查询来源 | 先排除再验签，独立绑定不受影响，无效和排空规则报错 |
| 2 结果控制 | Value、SetValue、Return、Error、SetError、ClearError | 单值类型、同步访问和末尾 error 静态检查，验证短路、清错、结果完整性和 Point 过期 |
| 3 结构体注解 | Annotate、Tag、Annotation、静态和动态参数 | 复用前两阶段绑定逻辑，验证显式覆盖批量、同级冲突、跨包私有切面、增量缓存和查询 |
| 4 模板 | hf aop gen | 从实际签名生成 Before、Guard、Around、Point，验证预览、拒绝覆盖、编译与执行 |
| 5 注释快照 | hf aop sync、过期检查和清理 | 复用最终包装代码，验证多目标、重复执行不改时间、清理还原、扫描器共存和默认构建无写入 |

## 验证和边界

- 在 Go 1.26 下运行 `GOWORK=off go test -race -count=1 ./src/aop ./src/internal/aop`，针对 CLI 和装配扫描增补集成测试。每次公开接口变化同步核对 `plans/api.txt`。
- 收尾复查 CLI、编译器、旧织入回归、文档链接和独立消费项目。按实际执行记录结果，跨版本结论以对应提交的 CI 为准。
- 运行时优化、防漏织入哨兵、模块外缓存和 Go 1.27 泛型方法属于独立工程议题。原生 go build 不织入的限制仍然存在。此次不迁移已有应用，不替换旧引擎。
- 每阶段可按提交逆序回退。回退前先清理生成快照，保留手写业务文件和自定义模板。
