# 配置的已知差异

三个探针用例都调用实际组件，单独记录差异，不计入一致用例。PHP 通过子类调用 `ProviderConfig::merge`，不涉及 Composer 扫描。

| 用例 | Hyperf 3.2.9（PHP） | Go M1 |
| --- | --- | --- |
| `config_map_wildcard_order` | 先写 b 再写 a，按插入顺序返回 `[8082,8081]` | 映射按键排序，得到 `[8081,8082]` |
| `provider_mixed_array` | 有名称的监听器与列表合并后同时保留字符串键和整数键 | 两份配置单独都有效，合并会产生混合数组，因此返回错误，探针原样记录错误信息 |
| `provider_priority_input_after_merge` | 合并后重读最初传入的优先级对象，其选择已更新为 Shared | 原值仍选 Local，合并后的新值选 Shared |

从 Go 模块根目录执行两端探针。

~~~sh
php -d swoole.use_shortname=Off limits/config/probe.php /path/to/vendor/autoload.php
go run ./limits/config/cmd/probe
~~~
