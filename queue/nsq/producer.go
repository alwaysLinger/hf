package nsq

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"

	"github.com/hyperf/hf/queue"
	client "github.com/nsqio/go-nsq"
)

// go-nsq's Producer hides the socket and cannot interrupt Connect or a
// blocked command submission. Keep its command codec, with one socket owned
// by the current caller. A nil socket in the slot means a fresh dial.
type producer struct {
	life     context.Context
	stop     context.CancelFunc
	slot     chan net.Conn
	identify *client.Command
}

func newProducer() (*producer, error) {
	cfg := settings()
	// A publish-only connection needs no idle reader. With feature
	// negotiation off, IDENTIFY and PUB each have exactly one OK reply.
	identify, err := client.Identify(map[string]any{
		"client_id": cfg.ClientID, "hostname": cfg.Hostname, "user_agent": cfg.UserAgent,
		"heartbeat_interval": -1, "feature_negotiation": false,
	})
	if err != nil {
		return nil, err
	}
	life, stop := context.WithCancel(context.Background())
	p := &producer{life: life, stop: stop, slot: make(chan net.Conn, 1), identify: identify}
	p.slot <- nil
	return p, nil
}

func (p *producer) close() {
	p.stop()
	if c := <-p.slot; c != nil {
		_ = c.Close()
	}
}

// Publish serializes calls on a dedicated TCP connection. The caller's
// deadline or six seconds, whichever comes first, covers admission, setup,
// writes and confirmation. Dial and writes also have a one-second cap.
// A lost reply after writing PUB returns queue.ErrPublishUnknown alongside
// the cause. Only a subsequent call can reconnect. Publish never replays.
func (d *Driver) Publish(ctx context.Context, m queue.Message) error {
	p := d.producer
	if err := p.canceled(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	data, err := queue.Encode(m)
	if err != nil {
		return err
	}
	var conn net.Conn
	select {
	case <-ctx.Done():
		return p.canceled(ctx)
	case <-d.closed:
		return queue.ErrClosed
	case conn = <-p.slot:
	}
	defer func() { p.slot <- conn }()
	// Only the slot owner may interrupt the connection. A canceled
	// waiter leaves the in-flight command alone.
	stop := context.AfterFunc(p.life, cancel)
	defer stop()
	if err := p.canceled(ctx); err != nil {
		return err
	}
	conn, err = p.send(ctx, conn, d.cfg, data)
	if err != nil {
		if cause := p.canceled(ctx); cause != nil && !errors.Is(err, cause) {
			return errors.Join(cause, err)
		}
	}
	return err
}

func (p *producer) canceled(ctx context.Context) error {
	if p.life.Err() != nil {
		return queue.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		if cause := context.Cause(ctx); cause != err {
			return errors.Join(err, cause)
		}
		return err
	}
	return nil
}

func (p *producer) send(ctx context.Context, c net.Conn, cfg Config, data []byte) (net.Conn, error) {
	deadline, _ := ctx.Deadline() // Publish always supplies a finite budget.
	fresh := c == nil
	var err error
	if fresh {
		dial := time.Now().Add(time.Second)
		c, err = (&net.Dialer{Deadline: dial}).DialContext(ctx, "tcp", cfg.Address)
		if err != nil {
			return nil, deadlineError(err, deadline, dial)
		}
	}
	interrupt := context.AfterFunc(ctx, func() { _ = c.Close() })
	err = c.SetReadDeadline(deadline)
	if err == nil && fresh {
		err = exchange(c, deadline, p.identify, true)
	}
	if err == nil {
		err = p.canceled(ctx)
	}
	if err == nil {
		err = exchange(c, deadline, client.Publish(cfg.Topic, data), false)
	}
	// An interrupted stream can carry a partial command or a late reply.
	// Never return it to the next caller, even if OK raced cancellation.
	if !interrupt() || err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// The socket timer can fire before ctx.Err becomes visible. Preserve the
// underlying timeout and distinguish the transport's own shorter limit.
func deadlineError(err error, deadline, limit time.Time) error {
	if limit.Before(deadline) || time.Now().Before(deadline) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
		return errors.Join(context.DeadlineExceeded, err)
	}
	return err
}

func exchange(c net.Conn, deadline time.Time, cmd *client.Command, identify bool) error {
	limit := time.Now().Add(time.Second)
	if deadline.Before(limit) {
		limit = deadline
	}
	if err := c.SetWriteDeadline(limit); err != nil {
		return err
	}
	if identify {
		if _, err := c.Write(client.MagicV2); err != nil {
			return deadlineError(err, deadline, limit)
		}
	}
	n, err := cmd.WriteTo(c)
	if err == nil {
		err = readOK(c)
		limit = deadline // Replies have the remainder of the call budget.
	}
	if err == nil {
		return nil
	}
	err = deadlineError(err, deadline, limit)
	if identify {
		return errors.Join(client.ErrIdentify{Reason: err.Error()}, err)
	}
	if _, rejected := err.(client.ErrProtocol); !rejected && n > 0 {
		return errors.Join(queue.ErrPublishUnknown, err)
	}
	return err
}

// Check the advertised frame length before allocating the response.
func readOK(c net.Conn) error {
	var size uint32
	if err := binary.Read(c, binary.BigEndian, &size); err != nil {
		return err
	}
	if size < 4 || size > 64<<10 {
		return errors.New("nsq: invalid reply length")
	}
	frame := make([]byte, size)
	if _, err := io.ReadFull(c, frame); err != nil {
		return err
	}
	kind, body, err := client.UnpackResponse(frame)
	if err != nil {
		return err
	}
	if kind == client.FrameTypeError {
		return client.ErrProtocol{Reason: string(body)}
	}
	if kind != client.FrameTypeResponse || string(body) != "OK" {
		return errors.New("nsq: unexpected reply")
	}
	return nil
}
