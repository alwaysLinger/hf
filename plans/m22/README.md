# M22 · ORM 提交与 MySQL 主从切换

[基线 71b7f42](https://github.com/hyperf/hyperf-go/commit/71b7f42712078246d2538393da92511df620e553) · [上期](../m21/README.md) · [108 组件矩阵](Hyperf_Go_M22_108组件迁移进度.csv) · [API 增量](api-additions.txt)

按 [Beta 清单](../m19/docs/beta.md) 第三组复核 database 和 db-connection，另 106 项保留上期记录。框架仍为 Alpha。公开接口沿用迁移后的模块名，新增两个编辑器方法，未新增依赖。

| 场景 | 验收断言 |
| --- | --- |
| [保存与回滚](../../src/orm/save_test.go) | 保存前事件修正标题，生成列参与回读。Updated 拒绝后父事务可继续，外层回滚不发布快照。第二条连接提交的列进入基线，不计入本次 Changes。暂缓的零值仍可继续保存。提交后观察者报错不撤销数据库结果，后续编辑受保护 |
| [PHP 部分同步](../../src/orm/save_php_test.go) | 固定 Hyperf 3.2.9 的 syncChanges 和 syncOriginalAttributes 仅同步标题。比较 Go 真实提交后与 PHP 内存模型的原始值、当前值、脏列、历史变化及 21 项判断。未对照 PHP 的数据库事务实现 |
| [主从切换](../../src/database/replica_test.go) | 私有双实例先暂停复制并追平，再停止复制、降级 101、提升 102。旧路由拒绝采样和旧位置，新路由拒绝跨路由位置。新写入后普通读可见旧值，按新位置读到新值。验证只有主库时的读路径 |

## 复测

在 Go 1.26.12 和 1.27.0 分别执行离线入口。核心检查核对 [API 快照](api.txt)，每个版本开启竞态检测。专项使用 [脚本](../../scripts/m22-data.sh)，通过提交标记 `[m20-live]` 复用现有 Actions 任务，结果以对应提交的 [CI 记录](https://github.com/hyperf/hyperf-go/actions) 为准。

~~~sh
make data-boundaries
bash scripts/check.sh
~~~

下面前两项需要 127.0.0.1 的 13306 端口提供一次性 MySQL 测试库 m3test，第二项另需按[固定依赖](../../src/archive/m2/verify/php-runtime/setup.sh)设置 HYPERF_PHP_HOME。第三项用非 root 身份在 14306 和 14307 启动两个临时 MySQL 实例，仅夹具内的临时账号可调整只读状态。

~~~sh
make data-boundaries-live
make data-boundaries-php
make data-boundaries-replica
~~~

[编辑器](../../docs/data/orm.md)保留同列后写覆盖语义，基线取自单次操作。[读位置](../../docs/data/database.md)要求各连接池固定指向单台服务器，切换时需重建路由。未覆盖双主、复制过滤、已开始会话中途换主及其他数据库方言。
