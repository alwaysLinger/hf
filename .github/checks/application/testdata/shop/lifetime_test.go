package wired_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"example.org/shop/orderstore"
	"example.org/shop/wired"
)

func TestShopLifetime(t *testing.T) {
	failure := errors.New("partial Redis startup")
	for _, name := range []string{"failure", "cancel", "close"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			orderstore.Calls, orderstore.Cancel, orderstore.Failure = nil, nil, nil
			switch name {
			case "failure":
				orderstore.Failure = failure
			case "cancel":
				orderstore.Cancel = cancel
			}
			app, err := wired.BuildContext(ctx)
			switch name {
			case "failure":
				if app != nil || !errors.Is(err, failure) || !strings.Contains(err.Error(), "*redis.Client") {
					t.Fatal("expected Redis constructor failure", err)
				}
			case "cancel":
				if app != nil || !errors.Is(err, context.Canceled) {
					t.Fatal("expected startup cancellation", err)
				}
			case "close":
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if err := app.Close(); err != nil {
						t.Fatal(err)
					}
				}
			}
			want := []string{"open db", "open redis", "close redis", "close db"}
			if !slices.Equal(orderstore.Calls, want) {
				t.Fatalf("resource lifetime: got %v, want %v", orderstore.Calls, want)
			}
		})
	}
}
