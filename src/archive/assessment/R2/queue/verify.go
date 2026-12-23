// Verify the hand-off at the format boundary. No PHP object deserialization in Go.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

type Event struct {
	Version  int    `json:"version"`
	Tenant   string `json:"tenant"`
	ID       string `json:"id"`
	Attempts int    `json:"attempts"`
}

func main() {
	old, err := os.ReadFile(os.Args[1] + "/legacy.bin")
	if err != nil {
		panic(err)
	}
	data, err := os.ReadFile(os.Args[1] + "/event.json")
	if err != nil {
		panic(err)
	}
	if json.Valid(old) {
		panic("unexpected JSON")
	}
	var ev Event
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ev); err != nil || !json.Valid(data) || ev != (Event{1, "demo", "A1", 0}) {
		panic("bad event payload")
	}
	fmt.Println("PASS: default PHP JobMessage rejected as JSON, versioned PHP event decoded by Go.")
}
