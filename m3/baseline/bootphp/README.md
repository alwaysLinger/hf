# Hyperf 启动对照

从 Go 模块根目录执行。使用 `verify/php-runtime` 准备的 Hyperf 3.2.9 宿主。正常执行时标准输出只有一行 JSON。

~~~bash
home="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
"$home/bin/php" -d swoole.use_shortname=Off bootphp/probe.php "$home/root/vendor/autoload.php"
~~~

~~~json
{"shop":{"prefix":"order","region":"cn"},"boot":1,"before":0,"after":1,"same":true}
~~~

| 字段 | 观测位置 |
| --- | --- |
| `shop` | 两个包分别提供 `prefix` 和 `region`。工厂经构造函数注入 `ConfigInterface`，读取合并结果并确认与容器中的配置对象相同。 |
| `boot` | 通过容器获取 `ApplicationInterface`，由 Hyperf 的 `ApplicationFactory` 派发 `BootApplication`，记录自定义监听器收到的事件次数。 |
| `before`、`after` | 应用启动后，分别在首次获取 `Shop` 之前和连续两次 `get` 之后读取工厂实际调用计数。 |
| `same` | 比较两次获取的对象标识。 |

探针还会检查启动监听器、工厂及 `ProviderConfig::load()` 看到的配置一致。随后派发 `OrderPaid`，断言先触发优先级 20 的接口监听器，再触发优先级 10 的父类监听器。两项断言失败时进程报错退出，成功时不增加 JSON 字段。

## 发现路径和边界

`bootphp` 是独立的本地 Composer 项目。锁文件由 Composer 2.11.4 使用两个 `path` 仓库包离线生成。运行时复用外部宿主的 Composer 类加载器，仅读取包清单中的 PSR-4 路径并调用 `addPsr4`，省去第二套 `vendor`。Hyperf 自行从这里的 `composer.lock` 读取 `extra.hyperf.config`、发现业务提供者并合并配置，探针没有传入提供者列表。

外部宿主的核心类由传入的 `vendor/autoload.php` 提供。`config/autoload/dependencies.php` 显式引入 Hyperf 配置、事件及框架三个组件的依赖映射。业务包的工厂及监听器由真实的 `DefinitionSourceFactory`、`Container` 和事件组件根据发现结果装配。运行探针无需安装包或修改宿主目录。此范围不覆盖宿主其他组件的发现、注解扫描、代理生成、CLI 命令调度或网络服务启动。

若需复核锁文件，可在临时副本中执行以下命令。Packagist 已在项目中禁用。

~~~bash
home="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
tmp="$(mktemp -d)"
cp -R bootphp/composer.json bootphp/packages "$tmp/"
(
    cd "$tmp" || exit 1
    export COMPOSER_DISABLE_NETWORK=1 COMPOSER_HOME="$tmp/home"
    "$home/bin/php" -d swoole.use_shortname=Off "$home/bin/composer.phar" update \
        --no-install --no-plugins --no-scripts --no-audit --no-interaction --no-progress
)
cmp bootphp/composer.lock "$tmp/composer.lock"
~~~

反向验证时仅在项目副本的 `composer.lock` 中删除某个包的 `extra.hyperf.config`，保留其类文件和 PSR-4 声明。移除订单包的声明会导致工厂绑定缺失，移除地区包的声明会使启动监听器核验失败。
