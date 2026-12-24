# M15 · Hyperf 组件装配语义对照

[实测脚本](../../../scripts/m15-php.sh) 在临时目录启动 Hyperf 3.2.9、PHP 8.4.27 和 Swoole 6.3.2。把两个合成组件的 `extra.hyperf.config` 写入复制的 Composer 锁文件，注册本地 PSR-4 路径，随后使用真实的 [ProviderConfig](https://github.com/hyperf/hyperf/blob/v3.2.9/src/config/src/ProviderConfig.php)、[DefinitionSourceFactory](https://github.com/hyperf/hyperf/blob/v3.2.9/src/di/src/Definition/DefinitionSourceFactory.php) 和 [ClassLoader](https://github.com/hyperf/hyperf/blob/v3.2.9/src/di/src/ClassLoader.php) 完成发现、构造和代理生成。测试结束后移除临时工程。未向 Packagist 发布组件，也未启动 HTTP 服务。

## 迁移时需要确认的差异

| 行为 | PHP 实测 | Go 迁移方式 |
| --- | --- | --- |
| 发现与配置 | 两个提供者按锁文件顺序执行。列表追加，同名标量变为列表。两次加载只调用一次，清除缓存后再次调用 | 在 `modules/` 下用 `//hyperf:component` 显式标记第三方包的空白导入。生成装配按优先级与包路径确定顺序。每次构建调用 [provider.Assemble](../../../src/provider/source.go) 合并数据。依赖、切面等可执行项改用声明 |
| 多实现选择 | `PriorityDefinition` 的 20 胜过 10。两个不同类同为 10 时后者胜出 | 隐式注入遇到最高优先级并列会报歧义。可在构造器上用 `//hyperf:bind Store` 唯一指定实现 |
| 接口与具体类型 | `get(Store::class)` 与 `get(Primary::class)` 各自缓存，返回不同对象 | [di.Bind](../../../src/di/bind.go) 将接口作为实现的别名。两种 `Get` 共享对象及清理责任。依赖不同实例来隔离状态的代码需要改为独立构造或作用域 |
| 新建根对象 | `make(Reader::class)` 新建读取器，内部依赖仍共享。通过接口调用 `make` 也不会覆盖原缓存 | `di.Make` 新建根对象，构造时通过 `di.Get` 获取的依赖共享。临时资源由调用者释放 |
| 上下文 | 两个 Swoole 协程各自用 `Context::getOrSet` 保存读取器。协程内重复获取相同对象，跨协程共享底层服务 | HTTP 请求和 CLI 命令各有自己的 [Scope](../../../src/di/scope.go)。用 `//hyperf:provide scoped` 声明构造器，传递同一上下文即可复用。开新 goroutine 时传入原上下文仍会共享作用域 |

## 切面如何验证

[PHP 夹具](../../../src/fixtures/m15/probe.php) 检查实际加载的 `Reader` 路径确实来自临时代理目录。策略和审计切面各通过构造器注入同一个记录器。断言同时核对执行顺序、返回值与异常对象。

- 正常读取时依次执行 `policy.before → audit.before → body → audit.after → policy.after`。策略优先级 100，审计优先级 10。
- 读取 `private` 时策略返回 `denied`，只出现策略自身的两条记录。业务抛出异常时，两层清理仍会执行，调用方收到原异常。
- 方法体已执行后，策略再次调用 `process()` 会抛出 DI 异常，方法体只执行一次。Go 通过 `//hyperf:weave Run once self.guard:100 audit:10` 显式启用每层只允许调用一次下游的保护。重复调用返回 [aspect.ErrNextCalled](../../../src/aspect/aspect.go)。这里没有推断 PHP 在内层已短路、方法体尚未执行时的行为。

## 复测

在仓库根目录执行。首次安装需要 Linux x86-64，并会下载已锁定版本的依赖。已有隔离环境时将 `HYPERF_PHP_HOME` 设为对应绝对路径，只执行最后一行。

~~~bash
export HYPERF_PHP_HOME="$(mktemp -d)/runtime"
bash src/archive/m2/verify/php-runtime/setup.sh
bash scripts/m15-php.sh
~~~

脚本检查 PHP 退出状态和末尾的 `M15 PHP parity passed`。这里记录的是上游行为。Go 端用各自的单元测试与生成项目验证，未在两个语言运行时之间直接共享容器。
