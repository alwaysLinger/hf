package main

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestStandalone(t *testing.T) {
	if os.Getenv("M3_REDIS_POOL_TEST") != "1" {
		t.Skip("set M3_REDIS_POOL_TEST=1 on M3 Redis fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	got, err := run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !got.OK || got.Passed != 8 || len(got.Cases) != 8 {
		t.Fatalf("unexpected result: %+v", got)
	}
}
