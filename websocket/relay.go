package websocket

import (
	"context"
	"encoding/json"

	"github.com/redis/go-redis/v9"
)

// Relay forwards messages over a dedicated, trusted Redis Pub/Sub channel.
// It does not persist publications, authenticate publishers or confirm delivery.
type Relay struct {
	client  redis.UniversalClient
	channel string
	cancel  context.CancelFunc
	done    chan struct{}
}
type packet struct {
	Key     string
	Payload Message
}

// Subscribe waits for Redis subscription confirmation. deliver runs in order
// on the reader goroutine. It must return promptly and must not call Close.
// Use separate channels for socket IDs and Socket.IO room destinations.
func Subscribe(ctx context.Context, client redis.UniversalClient, channel string, deliver func(string, Message) error, onError func(error)) (*Relay, error) {
	stream := client.Subscribe(ctx, channel)
	if _, err := stream.Receive(ctx); err != nil {
		stream.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &Relay{client, channel, cancel, make(chan struct{})}
	go func() {
		defer close(r.done)
		defer stream.Close()
		receive := stream.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-receive:
				if !ok {
					return
				}
				var p packet
				err := json.Unmarshal([]byte(msg.Payload), &p)
				if err == nil {
					err = deliver(p.Key, p.Payload)
				}
				if err != nil && onError != nil {
					onError(err)
				}
			}
		}
	}()
	return r, nil
}

func (r *Relay) Publish(ctx context.Context, key string, m Message) error {
	data, err := json.Marshal(packet{key, m})
	if err != nil {
		return err
	}
	return r.client.Publish(ctx, r.channel, data).Err()
}

// Close waits for the subscription worker, leaving the caller's Redis client open.
func (r *Relay) Close() error {
	r.cancel()
	<-r.done
	return nil
}
