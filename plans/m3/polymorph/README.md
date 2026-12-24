# 按显式类型表匹配事件监听器

[订单监听差异](../limits/bindings/README.md) 中，`event.New()` 精确匹配 `OrderPaid`，只会触发 `send_receipt`。使用 [event.NewNamed](../../../src/archive/m3/event/names.go) 声明父类和接口后，同一组监听器依次执行 `audit`、`update_order`、`send_receipt`。原有精确匹配 API 保持不变。

~~~go
d, err := event.NewNamed(map[string][]string{
    "OrderPaid":     {"OrderEvent", "Auditable"},
    "OrderRefunded": {"OrderEvent", "Auditable"},
    "OrderDraft":    {"OrderEvent"},
})
if err != nil {
    return err
}
if err := d.On("Auditable", 30, audit); err != nil {
    return err
}
return d.Dispatch(ctx, "OrderPaid", order)
~~~

每个键是派发时提供的具体类型名。值需要列全可命中的父类和接口，包括多层继承关系。适配器不扫描代码，不推断传入对象的类型，也不递归推导关系。新增子类需要同步更新表并重建分发器。未声明的名称仍按精确匹配处理，调用方负责保证载荷类型与监听器兼容。

`NewNamed` 预编译反向索引。一次 `On` 在同一把锁下向所有匹配队列登记，随后由原分发器按优先级和全局登记顺序执行。表内重复名称只匹配一次，重复调用 `On` 则保留每次登记。首次派发按具体名称固定队列，空队列也会固定。晚登记的接口监听器对已派发的 `OrderPaid` 无效，但尚未派发的 `OrderRefunded` 能收到它。

## 复测

[PHP 探针](../../../src/archive/m3/polymorph/probe.php) 直接调用 Hyperf 3.2.9 的 [ListenerProvider](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/event/src/ListenerProvider.php) 与 [EventDispatcher](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/event/src/EventDispatcher.php)。[Go 探针](../../../src/archive/m3/polymorph/cmd/probe/main.go) 走可选适配器。两端分别记录 12 组调用轨迹，覆盖订单支付与退款、仅匹配父类或接口、无关类型、精确匹配回退、跨类型同级交错、重复登记和晚登记。上游概念见 [docs/zh-cn/event.md](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/event.md)。

在模块根目录运行以下命令。

~~~bash
go test -race ./event/...
"$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off polymorph/probe.php "$HYPERF_PHP_HOME/root/vendor/autoload.php"
go run ./polymorph/cmd/probe
~~~
