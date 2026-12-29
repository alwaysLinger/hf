package rpc

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"
)

const (
	pricingService = "PricingService"
	pricingMethod  = "/pricing/quote"
	pricingOrder   = "18446744073709551615"
	pricingAmount  = "1234567890123456.7890"
)

type pricingQuote struct {
	ID     string `json:"id"`
	Amount string `json:"amount"`
}

type pricingResult struct {
	ID     string `json:"id"`
	Amount string `json:"amount"`
	Node   string `json:"node"`
}

type registryFixture struct {
	t                   *testing.T
	origin, php, suffix string
	agent               *http.Client
}

func (f *registryFixture) key(id string) string { return id + "-" + f.suffix }

func (f *registryFixture) check(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *registryFixture) get(path string, dst any) {
	f.t.Helper()
	res, err := f.agent.Get(f.origin + path)
	f.check(err)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		f.t.Fatalf("%s: %s", path, res.Status)
	}
	f.check(json.NewDecoder(res.Body).Decode(dst))
}

type phpReport struct {
	Node string
	IDs  []string
	Port int
}

// Both registries use the same PHP server. Its exit report includes all
// handler invocations, including any sent after a provider was withdrawn.
func (f *registryFixture) startPHP(cmd *exec.Cmd, node string) func() int {
	t := f.t
	var log bytes.Buffer
	cmd.Stderr = &log
	in, err := cmd.StdinPipe()
	f.check(err)
	out, err := cmd.StdoutPipe()
	f.check(err)
	f.check(cmd.Start())
	lines := bufio.NewScanner(out)
	var ready phpReport
	t.Cleanup(func() {
		_, _ = in.Write([]byte("quit\n"))
		in.Close()
		var report phpReport
		ok := lines.Scan() && json.Unmarshal(lines.Bytes(), &report) == nil
		var extra []string
		for lines.Scan() {
			extra = append(extra, lines.Text())
		}
		err := cmd.Wait()
		var ids []string
		if node != "bad" {
			ids = []string{"go-" + node + "-1", "go-" + node + "-2"}
		}
		if err != nil || lines.Err() != nil || !ok || len(extra) > 0 || log.Len() > 0 || report.Node != node || report.Port != ready.Port || !slices.Equal(report.IDs, ids) {
			t.Errorf("PHP %s: exit=%v scan=%v report=%+v extra=%v stderr=%s", node, err, lines.Err(), report, extra, log.String())
		} else {
			t.Logf("PHP received %+v", report)
		}
	})
	return func() int {
		if !lines.Scan() || json.Unmarshal(lines.Bytes(), &ready) != nil || ready.Port <= 0 || ready.Port > 65535 {
			t.Fatalf("PHP %s did not start: %q", node, lines.Text())
		}
		return ready.Port
	}
}

func newRegistryFixture(t *testing.T, flag, addr string) *registryFixture {
	t.Helper()
	if os.Getenv(flag) != "1" {
		t.Skip("requires a disposable registry and Hyperf runtime")
	}
	origin, home := os.Getenv(addr), os.Getenv("HYPERF_PHP_HOME")
	if !regexp.MustCompile(`^http://127\.0\.0\.1:[1-9][0-9]{0,4}$`).MatchString(origin) || !filepath.IsAbs(home) {
		t.Fatal("expected loopback registry and an absolute HYPERF_PHP_HOME")
	}
	agent := &http.Client{Timeout: 3 * time.Second, Transport: new(http.Transport), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(agent.CloseIdleConnections)
	return &registryFixture{t: t, origin: origin, php: filepath.Join(home, "bin", "php"), suffix: rand.Text(), agent: agent}
}
