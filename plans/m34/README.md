# M34 · 独立组件安装与配置发布

[上期](../m33/README.md) · [基线 159eff3](https://github.com/hyperf/hyperf-go/commit/159eff3f78c2ec45ddc9c8c468999e0ec6b8bc11) · [108 组件矩阵](Hyperf_Go_M34_108组件迁移进度.csv) · [API 快照](api.txt) · [新增 API](api-additions.txt) · [组件开发手册](../../docs/core/components.md)

直接验证 config、di、framework 和 devtool，其余 104 项沿用上期。未新增框架模块依赖。

## 验收范围

- 使用编译期常量声明可选版本区间及静态模板。校验实际框架版本，不把本地目录替换当作固定版本。未声明区间的组件保留装配检查。
- 从临时文件代理安装独立模块的子包。合成框架版本仅用于测试。验证不兼容版本与错误声明安装失败后 go.mod、go.sum、注册文件及生成物不变。交换文件前检查用户修改。此回滚覆盖命令返回的错误，不承诺跨进程崩溃恢复。
- 在固定版本的独立项目中核对配置默认值、静态发布、已有文件保护、配置覆盖和移除。随附框架项目另外核对数据库、Redis、队列和 Sentry 的四份模板。未连接公共组件仓库、项目密钥或生产服务。

## 复测

使用 Linux 与 Go 1.26.12、1.27.0。核心测试使用已缓存的模块。联测会在临时目录创建文件代理、独立模块和消费项目，需预取框架 Go 依赖。无需外部数据库。

~~~bash
make component-check
make component-live
bash scripts/check.sh
~~~

提交标记 `[m34-live]` 启动双版本专项。检查 10 个核心测试、主应用再生成、独立项目安装与回滚、模板发布、API 和类型兼容性以及格式。以对应提交的 [Actions](https://github.com/hyperf/hyperf-go/actions/workflows/ci.yml) 为准。发版流程保持独立。
