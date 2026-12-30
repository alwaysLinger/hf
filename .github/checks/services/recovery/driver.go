package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var admin = &http.Client{Timeout: 4500 * time.Millisecond}

type process struct {
	URL     string
	PID     int
	cmd     *exec.Cmd
	stopped bool
	log     *journal
}

func start(role string, j *journal) *process {
	now := time.Now()
	exe, e := os.Executable()
	fail(e)
	cmd := exec.Command(exe, role)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.Stderr = os.Stderr
	pipe, e := cmd.StdoutPipe()
	fail(e)
	fail(cmd.Start())
	p := &process{PID: cmd.Process.Pid, cmd: cmd, log: j}
	ready := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(pipe).ReadString('\n'); ready <- strings.TrimSpace(line) }()
	select {
	case url := <-ready:
		if strings.HasPrefix(url, "http://127.0.0.1:") {
			p.URL = url
		}
	case <-time.After(5 * time.Second):
	}
	if p.URL == "" {
		cmd.Process.Kill()
		cmd.Wait()
		panic("child did not start: " + role)
	}
	j.put(event{"start", now.UnixNano(), time.Since(now).Nanoseconds(), p.PID, p.URL, role})
	return p
}
func (p *process) stop() {
	if p == nil || p.stopped {
		return
	}
	p.stopped = true
	now := time.Now()
	fail(p.cmd.Process.Signal(syscall.SIGTERM))
	done := make(chan error, 1)
	go func() { done <- p.cmd.Wait() }()
	select {
	case e := <-done:
		fail(e)
	case <-time.After(5 * time.Second):
		p.cmd.Process.Kill()
		<-done
		panic("SIGTERM timeout")
	}
	p.log.put(event{"exit", now.UnixNano(), time.Since(now).Nanoseconds(), p.PID, p.URL, ""})
}

type event struct {
	Kind        string
	At, Elapsed int64
	PID         int
	URL, Value  string
}

func get[T any](url string) T {
	var v T
	res, e := admin.Get(url)
	fail(e)
	defer res.Body.Close()
	require(res.StatusCode == 200, "GET %s: %d", url, res.StatusCode)
	fail(json.NewDecoder(res.Body).Decode(&v))
	return v
}
func (p *process) command(path string) {
	res, e := admin.Post(p.URL+"/_"+path, "text/plain", nil)
	fail(e)
	defer res.Body.Close()
	require(res.StatusCode == 204, "POST %s: %d", path, res.StatusCode)
}
func directory() (string, string) {
	rows := get[map[string]struct {
		Service, Address string
		Port             int
		Meta             map[string]string
	}](consulURL + "/v1/agent/services")
	entry, ok := rows[service]
	if !ok {
		return "", ""
	}
	require(entry.Service == service && entry.Address == "127.0.0.1" && entry.Meta["Path"] == "/rpc", "unexpected registration")
	return fmt.Sprintf("http://%s:%d/rpc", entry.Address, entry.Port), entry.Meta["hf_group_owner"]
}

type exerciseRun struct {
	front, peer             *process
	events, samples, phases *journal
	previous                string
	priorURL                string
	seq                     int
	responses               atomic.Uint64
	faults                  bool
	client                  *http.Client
}

func (x *exerciseRun) join() time.Time {
	startAt := time.Now()
	x.peer = start("peer", x.events)
	target := x.peer.URL + "/rpc"
	observed, owner := directory()
	require(observed == target && owner != "" && owner != x.previous && target != x.priorURL, "registration did not change")
	x.previous = owner
	x.priorURL = target
	for get[string](x.front.URL+"/_member") != target {
		require(time.Since(startAt) < 5*time.Second, "new member did not become routable")
		time.Sleep(40 * time.Millisecond)
	}
	confirmed := time.Now()
	x.events.put(event{"join", startAt.UnixNano(), confirmed.Sub(startAt).Nanoseconds(), x.peer.PID, target, owner})
	return confirmed
}
func (x *exerciseRun) withdraw(probe bool) {
	now := time.Now()
	if probe {
		x.peer.command("drain")
		req, e := http.NewRequest(http.MethodPost, x.peer.URL+"/rpc", strings.NewReader("{}"))
		fail(e)
		id := "drain-" + strconv.Itoa(x.peer.PID)
		req.Header.Set("X-Request-ID", id)
		response, e := admin.Do(req)
		fail(e)
		body := readBody(response.Body)
		response.Body.Close()
		require(response.StatusCode == 503 && strings.TrimSpace(string(body)) == "shutting down", "drain accepted POST")
		x.events.put(event{"drain503", now.UnixNano(), time.Since(now).Nanoseconds(), x.peer.PID, x.peer.URL, id})
	}
	x.peer.command("withdraw")
	registered, _ := directory()
	require(registered == "", "residual registration")
	for get[string](x.front.URL+"/_member") != "" {
		require(time.Since(now) < 5*time.Second, "empty directory not applied")
		time.Sleep(40 * time.Millisecond)
	}
	x.events.put(event{"withdraw", now.UnixNano(), time.Since(now).Nanoseconds(), x.peer.PID, x.peer.URL, ""})
}

type point struct {
	Phase, ID          string
	Wake, Begin        int64
	Plan, Lag, Elapsed int64
	Status             int
	Body               answer
	Error              string
}

func requestID(n int) string { return fmt.Sprintf("req%05d", n) }
func (x *exerciseRun) send(phase string, n int, due, wake time.Time) {
	begun := time.Now()
	id := requestID(n)
	req, e := http.NewRequest(http.MethodGet, x.front.URL+"/catalog/999/"+id, nil)
	fail(e)
	req.Header.Set("X-Request-ID", id)
	req.Header.Set("Traceparent", fmt.Sprintf("00-%032x-0000000000000001-01", n))
	v := point{ID: id, Phase: phase, Plan: due.UnixNano(), Wake: wake.UnixNano(), Begin: begun.UnixNano(), Lag: time.Since(due).Nanoseconds()}
	defer func() { x.samples.put(v) }()
	if v.Lag > int64(100*time.Millisecond) {
		v.Error = "slot missed"
		return
	}
	res, e := x.client.Do(req)
	if e != nil {
		v.Error = e.Error()
		v.Elapsed = time.Since(due).Nanoseconds()
		return
	}
	x.responses.Add(1)
	b, e := io.ReadAll(io.LimitReader(res.Body, 8192))
	v.Elapsed = time.Since(due).Nanoseconds()
	res.Body.Close()
	v.Status = res.StatusCode
	if e != nil {
		v.Error = e.Error()
	} else if e = json.Unmarshal(b, &v.Body); e != nil {
		v.Error = e.Error()
	}
}

type segment struct {
	Name, Fault         string
	First, N, Peer      int
	Start, Trigger, End int64
	Stats               counters
}

func (x *exerciseRun) mark(label string) {
	for _, child := range []*process{x.front, x.peer} {
		child.command("sample?label=" + label)
	}
}
func (x *exerciseRun) retention(id string, due time.Time) {
	for _, at := range []time.Duration{1250 * time.Millisecond, 3700 * time.Millisecond} {
		time.Sleep(time.Until(due.Add(at)))
		t := time.Now()
		state := get[string](x.front.URL + "/_job?id=" + id)
		x.events.put(event{"lookup", t.UnixNano(), time.Since(t).Nanoseconds(), x.front.PID, id, state})
	}
}
func (x *exerciseRun) phase(name, fault string, n int, trigger time.Time) {
	fmt.Fprintln(os.Stderr, "stage", name, fault)
	s := segment{Name: name, Fault: fault, First: x.seq + 1, N: n, Peer: x.peer.PID}
	if !trigger.IsZero() {
		s.Trigger = trigger.UnixNano()
	}
	first := time.Now()
	s.Start = first.UnixNano()
	var wg sync.WaitGroup
	if strings.HasSuffix(name, "healthy") {
		offset := (10 - s.First%10) % 10
		wg.Go(func() { x.retention(requestID(s.First+offset), first.Add(time.Duration(offset)*40*time.Millisecond)) })
	}
	slots := make(chan struct{}, 32)
	for i := range n {
		due := first.Add(time.Duration(i) * 40 * time.Millisecond)
		time.Sleep(time.Until(due))
		wake := time.Now()
		x.seq++
		seq := x.seq
		select {
		case slots <- struct{}{}:
			wg.Go(func() { defer func() { <-slots }(); x.send(name, seq, due, wake) })
		default:
			x.samples.put(point{ID: requestID(seq), Phase: name, Plan: due.UnixNano(), Error: "concurrency cap"})
		}
	}
	wg.Wait()
	time.Sleep(time.Until(first.Add(time.Duration(n) * 40 * time.Millisecond)))
	s.End = time.Now().UnixNano()
	// Missed slots and transport errors fail verification. Wait only for
	// requests with a response. Other slots may never reach the front end,
	// so waiting for their metrics would extend every subsequent phase
	// and can hide the entire circuit cooldown.
	target := x.responses.Load()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.Stats = get[counters](x.front.URL + "/_counts")
		if s.Stats.Sent+s.Stats.Dropped >= target && (fault != "" || s.Stats.Jobs.Outstanding == 0) {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	x.phases.put(s)
	x.mark(name)
}
func (x *exerciseRun) round(i int, n int) {
	prefix := fmt.Sprintf("r%d-", i)
	x.phase(prefix+"healthy", "", 125, time.Time{})
	fault := ""
	if x.faults {
		fault = "503"
		if i == 2 {
			fault = "timeout"
		}
		x.front.command("pump?pause=1")
		x.peer.command("mode?value=" + fault)
	}
	x.phase(prefix+"fault", fault, 50, time.Time{})
	resume := time.Now()
	if x.faults {
		x.peer.command("mode?value=ok")
		x.front.command("pump?pause=0")
	}
	x.phase(prefix+"resume", "", n, resume)
	fault = ""
	if x.faults {
		x.front.command("pump?pause=1")
		x.withdraw(true)
		fault = "empty"
	}
	x.phase(prefix+"drain", fault, 50, time.Time{})
	resume = time.Now()
	if x.faults {
		x.peer.stop()
		resume = x.join()
		x.front.command("pump?pause=0")
	}
	x.phase(prefix+"restart", "", n, resume)
	time.Sleep(time.Second)
	x.mark(prefix + "stable")
}
func collector() func() {
	l := listen()
	received := openLog("envelopes")
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := bytes.Split(bytes.TrimSpace(readBody(r.Body)), []byte("\n"))
		var packet struct {
			Items []struct {
				Trace      string `json:"trace_id"`
				Name, Type string
				Value      int
			}
		}
		if r.URL.Path != "/api/1/envelope/" || len(b) != 3 || json.Unmarshal(b[2], &packet) != nil || len(packet.Items) != 1 || packet.Items[0].Type != "counter" || packet.Items[0].Name != "hf.recovery" || packet.Items[0].Value != 1 {
			w.WriteHeader(400)
			return
		}
		received.put(stamp{packet.Items[0].Trace, time.Now().UnixNano()})
		w.WriteHeader(200)
	})}
	go server.Serve(l)
	fail(os.Setenv("REC_SENTRY", "http://fixture@"+l.Addr().String()+"/1"))
	return func() { server.Close() }
}
func exercise(profile string) {
	startAt := time.Now()
	require(profile == "score" || profile == "rehearse", "unknown profile")
	require(service != "" && strings.HasPrefix(service, "recovery-"), "private service key required")
	stop := collector()
	defer stop()
	tr := &http.Transport{MaxIdleConnsPerHost: 32}
	defer tr.CloseIdleConnections()
	x := &exerciseRun{events: openLog("events"), samples: openLog("samples"), phases: openLog("phases"), faults: os.Getenv("REC_ARM") == "fault", client: &http.Client{Transport: monitored{tr, openLog("http-wire")}, Timeout: time.Second}}
	x.front = start("front", x.events)
	defer x.front.stop()
	defer func() { x.peer.stop() }()
	x.join()
	warm, n, rounds := 125, 250, 3
	if profile == "rehearse" {
		rounds = 2
	}
	x.phase("warm", "", warm, time.Time{})
	time.Sleep(time.Second)
	x.mark("stable")
	for i := 1; i <= rounds; i++ {
		x.round(i, n)
	}
	x.withdraw(false)
	x.peer.stop()
	x.front.stop()
	x.events.put(event{"complete", startAt.UnixNano(), time.Since(startAt).Nanoseconds(), os.Getpid(), os.Getenv("REC_ARM"), profile})
}
