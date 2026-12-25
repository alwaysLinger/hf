# M33 · 组件发现与配置装配

[上期](../m32/README.md) · [基线 b5de900](https://github.com/hyperf/hyperf-go/commit/b5de9006e720c918c0af21cff7cbb8180c1cbd4b) · [108 组件矩阵](Hyperf_Go_M33_108组件迁移进度.csv) · [API 快照](api.txt) · [新增 API](api-additions.txt) · [手册](../../docs/core/components.md)

直接验证 config、di、framework、db-connection、redis、async-queue 和 tracer。其余 101 项沿用前期。未新增主模块依赖，发版独立。

## 复测范围

- 使用 Go 选中的活动文件和带标记空白导入。检查多级依赖、菱形去重、显式重复和非法依赖。保留外部组件的 ConfigProvider、profile 和装配约束。
- 骨架增加 database、redis、sentry 选项。512 种选择进行模板语法与 JSON 检查。代表组合另行编译和运行，未逐个编译全部组合。旧模块版本沿用原有选项的应用构造方式。
- 使用本地临时模块代理验证无 replace 的固定版本应用，执行添加、移除、生成和清单稳定性检查。重新生成主应用并确认源码没有非预期改动。
- 随附框架应用对接隔离的 MySQL 8.4 和 Redis 8.0。检查就绪、库选择、消费组、业务查询、确认与关闭。Sentry 使用回环接收端，检查单次采集及禁用后保留指标。未使用真实业务凭据或远程 Sentry 项目。

## 命令

Linux 上分别使用 Go 1.26.12 和 1.27.0。核心检查使用已缓存的 Go 依赖和本地临时代理。联测需要 Docker、Python 3 及空闲的 13306 和 16379 回环端口。

~~~bash
make wiring-check
make wiring-live
bash scripts/check.sh
~~~

提交标记 `[m33-live]` 开启双版本专项，执行代表测试、应用构建、装配检查、API 快照与兼容性比较。以对应提交的 [Actions](https://github.com/hyperf/hyperf-go/actions/workflows/ci.yml) 日志为准。
