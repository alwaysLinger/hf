package reliable

import (
	"context"
	"testing"

	"github.com/huangdijia/hyperf-go/src/contextx"
	"github.com/huangdijia/hyperf-go/src/di"
	"github.com/huangdijia/hyperf-go/src/invocation"
	"github.com/huangdijia/hyperf-go/src/queue"
)

func TestM17InvocationReliable(t *testing.T) {
	parent, scope := invocation.Begin(t.Context(), invocation.Command, "worker")
	defer scope.Close()
	created, released := 0, 0
	service := di.NewScoped(func(ctx context.Context) (int, func() error, error) {
		created++
		return created, func() error { released++; return queue.ErrPermanent }, nil
	})
	fn := func(ctx context.Context, m queue.Message) error {
		if info, ok := invocation.Current(ctx); !ok || info.Kind != invocation.Job || info.Name != m.Name || contextx.Has(ctx, "active") {
			t.Fatal("missing or reused attempt", info)
		}
		if err := contextx.Set(ctx, "active", true); err != nil {
			t.Fatal(err)
		}
		n, err := service.Get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		switch n {
		case 1:
			panic("job")
		case 2:
			return context.DeadlineExceeded
		default:
			return nil
		}
	}
	for i, want := range []string{"panic", "timeout", "done"} {
		got := one(parent, fn, queue.Message{Name: "notification"})
		if got != want || released != i+1 || parent.Err() != nil || contextx.Has(parent, "active") {
			t.Fatal(got, released, parent.Err())
		}
	}
	t.Log("reliable queue isolated panic, timeout and committed attempts")
}
