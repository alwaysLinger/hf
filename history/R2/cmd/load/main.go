// Load driver. The fixed profile dispatches at scheduled times, including any queueing delay
// in scheduled_us. The closed profile bounds in-flight HTTP requests by worker count.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type sample struct {
	index                  int64
	start                  int64
	late, latency, consume int64
	status, cstatus        int
}

var endpoint = flag.String("base", "http://127.0.0.1:19100", "base URL")
var kind = flag.String("kind", "ping", "ping or submit")
var duration = flag.Duration("duration", 3*time.Second, "duration")
var rate = flag.Int64("rate", 0, "requests per second, 0 = closed loop")
var workers = flag.Int("workers", 4, "worker count")
var prefix = flag.String("prefix", "m", "ID prefix")
var dest = flag.String("out", "", "path for compressed raw samples")
var client = &http.Client{Transport: &http.Transport{MaxConnsPerHost: 64, MaxIdleConnsPerHost: 64, DisableCompression: true}, Timeout: 8 * time.Second}

func call(method, path string, body []byte) (int, []byte) {
	req, err := http.NewRequest(method, *endpoint+path, bytes.NewReader(body))
	if err != nil {
		panic(err)
	}
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	r, err := client.Do(req)
	if err != nil {
		return -1, nil
	}
	b, err := io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil {
		return -2, nil
	}
	return r.StatusCode, b
}
func measure(idx int64, target time.Time) sample {
	var s sample
	s.index = idx
	id := fmt.Sprintf("%s%d", *prefix, idx)
	tenant := fmt.Sprintf("t%d", idx%8)
	path := "/ping"
	method := "GET"
	var input []byte
	if *kind == "submit" {
		path = "/submit"
		method = "POST"
		input = []byte(fmt.Sprintf("{\"tenant\":%q,\"id\":%q,\"fail\":false}", tenant, id))
	}
	now := time.Now()
	s.start = now.UnixMicro()
	if *rate > 0 {
		s.late = now.Sub(target).Microseconds()
	}
	status, body := call(method, path, input)
	s.latency = time.Since(now).Microseconds()
	s.status = status
	if status != 200 {
		return s
	}
	if *kind == "ping" {
		var a struct{ OK bool }
		if json.Unmarshal(body, &a) != nil || !a.OK {
			s.status = -3
		}
	} else {
		var a struct {
			Tenant, ID string
			Created    bool
		}
		if json.Unmarshal(body, &a) != nil || !a.Created || a.ID != id || a.Tenant != tenant {
			s.status = -3
			return s
		}
		t := time.Now()
		st, b := call("POST", "/consume", []byte("{}"))
		s.consume = time.Since(t).Microseconds()
		s.cstatus = st
		var c struct{ Handled bool }
		if st == 200 && (json.Unmarshal(b, &c) != nil || !c.Handled) {
			s.cstatus = -3
		}
	}
	return s
}
func main() {
	flag.Parse()
	if *kind != "ping" && *kind != "submit" || *workers < 1 || *rate < 0 || *duration <= 0 {
		panic("invalid mode")
	}
	var wg sync.WaitGroup
	records := make([][]sample, *workers)
	var id atomic.Int64
	start := time.Now()
	end := start.Add(*duration)
	for w := 0; w < *workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]sample, 0, 20000)
			for {
				i := id.Add(1) - 1
				target := time.Now()
				if *rate > 0 {
					target = start.Add(time.Duration(i * int64(time.Second) / (*rate)))
				}
				if !target.Before(end) {
					break
				}
				if remaining := time.Until(target); remaining > 0 {
					time.Sleep(remaining)
				}
				buf = append(buf, measure(i, target))
			}
			records[w] = buf
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	n, bad := 0, 0
	for _, rs := range records {
		for _, s := range rs {
			n++
			if s.status != 200 || (*kind == "submit" && s.cstatus != 200) {
				bad++
			}
		}
	}
	fmt.Printf("{\"count\":%d,\"bad\":%d,\"seconds\":%.6f,\"start_us\":%d}\n", n, bad, elapsed.Seconds(), start.UnixMicro())
	if *dest != "" {
		f, err := os.Create(*dest)
		if err != nil {
			panic(err)
		}
		zip, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
		fmt.Fprintln(zip, "index,start_us,late_us,latency_us,status,consume_us,consume_status")
		for _, rs := range records {
			for _, s := range rs {
				fmt.Fprintf(zip, "%d,%d,%d,%d,%d,%d,%d\n", s.index, s.start, s.late, s.latency, s.status, s.consume, s.cstatus)
			}
		}
		if err := zip.Close(); err != nil {
			panic(err)
		}
		if err := f.Close(); err != nil {
			panic(err)
		}
	}
}
