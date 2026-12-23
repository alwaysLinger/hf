package memory

import (
	"context"
	"fmt"
	"github.com/redis/go-redis/v9"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

func TestLocal(t *testing.T) {
	var c Local
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 500 {
				c.Add(t.Context(), 1)
			}
		})
	}
	wg.Wait()
	if n, e := c.Load(t.Context()); e != nil || n != 2000 {
		t.Fatal(n, e)
	}
}
func TestShared(t *testing.T) {
	if os.Getenv("M4B_LIVE") != "1" {
		t.Skip("Redis required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16379", MaxRetries: -1})
	defer client.Close()
	if k := os.Getenv("HF_TEST_COUNTER"); k != "" {
		c, e := NewShared(client, k)
		if e != nil {
			t.Fatal(e)
		}
		for range 500 {
			if _, err := c.Add(ctx, 1); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	key := fmt.Sprint("hf:counter:test:", time.Now().UnixNano())
	defer client.Del(context.Background(), key)
	c, _ := NewShared(client, key)
	if n, e := c.Load(ctx); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestShared$")
			cmd.Env = append(os.Environ(), "HF_TEST_COUNTER="+key)
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Errorf("child %v %s", e, b)
			}
		})
	}
	wg.Wait()
	if n, e := c.Load(ctx); e != nil || n != 2000 {
		t.Fatal(n, e)
	}
	t.Log("4 child processes x 500 increments -> 2000")
}
