// Command probe exercises only the isolated M3 development database.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/huangdijia/hyperf-go/src/poolguard"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	result, err := poolguard.Probe(ctx, os.Getenv("M3_DSN"))
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if encodeErr := out.Encode(result); encodeErr != nil {
		fmt.Fprintln(os.Stderr, encodeErr)
		os.Exit(2)
	}
	if err != nil {
		os.Exit(1)
	}
}
