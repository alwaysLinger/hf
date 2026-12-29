package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"time"

	"example.org/hyperf-go/poolcheck"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var results []poolcheck.Report
	for _, reset := range []bool{true, false} {
		r, err := poolcheck.Run(ctx, reset)
		if err != nil {
			log.Fatalf("%v: %+v", err, r)
		}
		results = append(results, r)
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		log.Fatal(err)
	}
}
