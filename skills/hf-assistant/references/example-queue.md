# 队列任务首次失败后重试

在[最小应用](example-project.md)根目录新建 `retry_test.go`。用 `fake.NewPublisher(nil)` 接受一条消息，把记录交给真实的 `Worker.Handle`，让第一次处理在产生业务副作用前失败，第二次成功。`Attempts` 包含首次执行。

```go
package main

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/hyperf/hf/hftest/fake"
	"github.com/hyperf/hf/queue"
)

func TestRetry(t *testing.T) {
	var jobs queue.Registry
	var seen []string
	err := jobs.Handle("notify", func(_ context.Context, msg queue.Message) error {
		seen = append(seen, msg.ID)
		if len(seen) == 1 {
			return errors.New("temporarily unavailable")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := queue.NewWorker(&jobs, queue.Policy{Attempts: 2})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := queue.NewMessage("order-7", "notify", "paid")
	if err != nil {
		t.Fatal(err)
	}
	publisher := fake.NewPublisher(nil)
	if err := publisher.Publish(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	sent := publisher.Published()
	if len(publisher.Attempts()) != 1 || len(sent) != 1 {
		t.Fatal("expected one publication")
	}
	if err := worker.Handle(t.Context(), sent[0]); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(seen, []string{"order-7", "order-7"}) {
		t.Fatalf("unexpected attempts %v", seen)
	}
}
```

```sh
go test -count=1 -v -run '^TestRetry$' .
```

`TestRetry` 应通过，只发布一次，同一消息 ID 处理两次。若当前运行时提供 `Publisher.Verify`，可在读取 `Published()` 前加上 `if err := publisher.Verify(); err != nil { t.Fatal(err) }`。它检查发布器的预设次数，消费者的两次处理仍要单独核对。这里只验证进程内重试，不涉及代理确认或死信存储。实际[任务处理](hf-queue.md)要按消息 ID 和业务内容去重。若一直失败且未设置死信处理器，保留错误并查[失败恢复](hf-queue-recovery.md)，重放前先核对外部操作是否已成功。
