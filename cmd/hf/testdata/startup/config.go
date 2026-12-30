package probe

import (
	"context"
	"fmt"
	"os"
)

//hyperf:config 100
func ConfigProvider(ctx context.Context) (map[string]any, error) {
	if os.Getenv("SIGNAL_AT") == "config" {
		fmt.Println("config")
		<-ctx.Done()
		fmt.Println("canceled")
		return nil, ctx.Err()
	}
	return nil, nil
}
