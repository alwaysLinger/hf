# 排查测试启动时的配置错误

在[最小应用](example-project.md)根目录运行骨架自带的 `TestApp`。先用单条命令的临时环境变量复现失败，不改配置文件。以下语法适用于 POSIX shell。

```sh
HF_HTTP_MAX_JSON_BYTES=bad go test -count=1 -v -run '^TestApp$' .
```

预期测试失败，提示 `HF_HTTP_MAX_JSON_BYTES must be a positive integer`。此时 `wired.Build()` 尚未成功，先检查运行测试的终端或 CI 如何设置 JSON 字节上限。改为正整数字节数后再试。

```sh
HF_HTTP_MAX_JSON_BYTES=1048576 go test -count=1 -v -run '^TestApp$' .
```

应看到 `--- PASS: TestApp`。`[no tests to run]` 说明没选中测试，核对目录、包和测试名。若只有装配检查失败，运行 `hf check .` 查差异，确认声明无误后再运行 `hf generate .`。使用编译期切面的项目按[测试约定](hf-testing.md)选择 `hf go test`。更多线索见[排障](hf-debug.md)。

若使用 `hftest.New(t, wired.Build)` 的测试只提示应用构建失败，可先运行上面的骨架测试定位配置错误。`hftest` 会隐藏底层构建和清理错误中的敏感细节。构建成功后，参考[带校验的 HTTP 接口](example-http.md)核对响应和字段错误码。

## 准备两组订单

用 `go list github.com/hyperf/hf/hftest/factory` 检查当前应用是否包含测试工厂。在同一项目中新建 `orders_test.go`，用显式编号构造两组数据。

```go
package main

import (
	"testing"

	"github.com/hyperf/hf/hftest/factory"
)

func TestOrderFactory(t *testing.T) {
	type order struct {
		id   uint64
		paid bool
	}
	base := factory.New(func(id uint64) order { return order{id: id} })
	paid := base.State(func(o *order) { o.paid = true })
	rows, err := paid.MakeMany(101, 3)
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	for i, row := range rows {
		if row.id != uint64(101+i) || !row.paid || base.Make(row.id).paid {
			t.Fatal(row)
		}
	}
}
```

```sh
go test -count=1 -v -run '^TestOrderFactory$' .
```

应看到 `--- PASS: TestOrderFactory`。三笔已支付订单编号为 101、102、103，同一编号用基础工厂生成时仍未支付。若要写入隔离库，在 `transaction.Within` 中返回 `factory.CreateMany(ctx, tx.Nested, rows, orders.Create)`，其中 `orders` 为映射该行类型的[模型](hf-orm.md)。提交后用独立连接复核。若编号 103 写入失败，声明 `var row *factory.RowError`，验证 `errors.As(err, &row) && row.Row == 3`，再核对原错误和批次回滚结果。
