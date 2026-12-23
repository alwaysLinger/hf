# 容器和事件的三项已知差异

这些结果用于检查迁移风险，单独核对 PHP 与 Go 各自的观测值。

| 用例 | Hyperf 3.2.9 | Go M1 | 迁移影响 |
| --- | --- | --- | --- |
| `di_unregistered_invoice_service` | true | false | 仅登记发票存储时，Hyperf 可按构造参数装配发票服务。Go 需额外提供服务构造函数。 |
| `di_printer_factory_calls_before_get` | 0 | 1 | 首次获取打印服务前，Go 的 Build 已调用工厂。若工厂连接外部设备，启动阶段就会发生连接。 |
| `event_order_paid_listeners` | audit → update_order → send_receipt | send_receipt | Hyperf 的 instanceof 匹配接口、父类及具体类。Go 需将审计、订单更新也登记到 OrderPaid 名称下。 |

两组容器独立构建。两端都在记录工厂计数后连续取两次打印服务，确认两次返回同一个实例且工厂合计执行一次。Go 的 OrderPaid 实现 Auditable 接口并嵌入 OrderEvent，嵌入不具备 PHP 父类的子类型语义。事件派发使用三个不同优先级，具体事件名上的收据监听器作为对照。

从模块根目录运行以下命令。

~~~sh
php -d swoole.use_shortname=Off limits/bindings/probe.php /path/to/vendor/autoload.php
go run ./limits/bindings/cmd/probe
~~~
