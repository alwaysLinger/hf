package nsq

import (
	"context"
	"errors"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/hyperf/hf/queue"
)

// Constrain the advertised TCP receive window before the SYN so a small
// envelope reliably stalls in the kernel write, even on loopback.
func TestPublishWriteBudget(t *testing.T) {
	d, ln := localPublisher(t)
	raw, err := ln.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var sockErr error
	if err = raw.Control(func(fd uintptr) {
		sockErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 1024)
	}); err != nil || sockErr != nil {
		t.Fatal(err, sockErr)
	}
	msg, _ := queue.NewMessage("1", "save", "ok")
	done := startPublish(t.Context(), d, msg, hardStop)
	p := acceptPublisher(t, ln)
	p.ok(t)
	p.command(t, "PUB jobs\n")
	p.ok(t)
	checkPublish(t, done, nil, false)
	// Limit both real TCP buffers so a modest envelope stalls in Write.
	c := <-d.producer.slot
	err = c.(*net.TCPConn).SetWriteBuffer(1024)
	d.producer.slot <- c
	if err != nil {
		t.Fatal(err)
	}
	// JSON escaping expands this short input beyond both socket buffers.
	large := queue.Message{ID: "2", Name: "save", Payload: []byte(`"` + strings.Repeat("<", 2<<10) + `"`)}
	done = startPublish(t.Context(), d, large, publishBudget)
	err = checkPublish(t, done, context.DeadlineExceeded, true)
	if op, ok := errors.AsType[*net.OpError](err); !ok || op.Op != "write" {
		t.Fatal("did not interrupt a write", err)
	}

	// Cancellation may cut the command at any byte.
	if b, err := p.reader.ReadByte(); err != nil || b != 'P' {
		t.Fatalf("missing PUB bytes: %q %v", b, err)
	}
}
