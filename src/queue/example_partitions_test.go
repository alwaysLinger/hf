package queue_test

import (
	"context"
	"fmt"

	"github.com/hyperf/hyperf-go/src/queue"
)

func ExamplePartitions_Do() {
	partitions, err := queue.NewPartitions(8)
	if err != nil {
		panic(err)
	}
	ctx := context.Background()
	err = partitions.Do(ctx, "invoice-1", func(index int) error {
		fmt.Println(index)
		return nil
	})
	if err != nil {
		panic(err)
	}
	// Output: 2
}
