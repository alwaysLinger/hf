package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"hash/crc32"
	"os"
	"strconv"
	"strings"
	"time"
)

type M = map[string]any

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func emit(x any)  { must(json.NewEncoder(os.Stdout).Encode(x)) }
func n(i int) int { v, e := strconv.Atoi(os.Args[i]); must(e); return v }
func name(i int) string {
	v := os.Args[i]
	if !strings.HasPrefix(v, "m4.") {
		panic("local lab prefix required")
	}
	return v
}
func client(opts ...kgo.Opt) *kgo.Client {
	c, e := kgo.NewClient(append(opts, kgo.SeedBrokers("127.0.0.1:19092"))...)
	must(e)
	return c
}
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	op, t := os.Args[1], name(2)
	if op == "consume" || op == "watch" {
		group := name(3)
		opts := []kgo.Opt{kgo.ConsumeTopics(t), kgo.ConsumerGroup(group), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()), kgo.DisableAutoCommit(), kgo.Balancers(kgo.RangeBalancer()), kgo.SessionTimeout(3 * time.Second), kgo.RebalanceTimeout(8 * time.Second), kgo.HeartbeatInterval(500 * time.Millisecond)}
		if op == "watch" {
			opts = append(opts, kgo.OnPartitionsAssigned(func(_ context.Context, _ *kgo.Client, p map[string][]int32) { emit(M{"assigned": p[t]}) }), kgo.OnPartitionsRevoked(func(_ context.Context, _ *kgo.Client, p map[string][]int32) { emit(M{"revoked": p[t]}) }))
		}
		c := client(opts...)
		defer c.Close()
		for i := 0; ; {
			f := c.PollRecords(ctx, 1)
			if es := f.Errors(); len(es) > 0 {
				panic(es[0].Err)
			}
			must(ctx.Err())
			for _, r := range f.Records() {
				i++
				emit(M{"topic": r.Topic, "key": string(r.Key), "partition": r.Partition, "offset": r.Offset, "body": json.RawMessage(r.Value)})
				if op == "consume" && len(os.Args) > 5 && os.Args[5] == "gate" {
					for i := 0; i <= 800; i++ {
						if _, err := os.Stat(os.Getenv("M4_ACK_FILE")); err == nil {
							break
						}
						if i == 800 {
							panic("application commit timed out")
						}
						time.Sleep(20 * time.Millisecond)
					}
				}

				if op == "consume" && len(os.Args) > 5 && os.Args[5] == "hold" && i == n(4) {
					<-ctx.Done()
					panic("controller did not interrupt")
				}
				must(c.CommitRecords(ctx, r))
				if op == "consume" && i == n(4) {
					return
				}
			}
		}
	}
	opts := []kgo.Opt{kgo.RequiredAcks(kgo.AllISRAcks()), kgo.ProducerBatchCompression(kgo.NoCompression())}
	if op == "aligned" {
		// Compatible with longlang/phpkafka DefaultPartitioner for non-null keys on 64-bit PHP.
		opts = append(opts, kgo.RecordPartitioner(kgo.StickyKeyPartitioner(func(key []byte, n int) int { return int(crc32.ChecksumIEEE(key) % uint32(n)) })))
	} else if op != "automatic" {
		opts = append(opts, kgo.RecordPartitioner(kgo.ManualPartitioner()))
	}
	c := client(opts...)
	defer c.Close()
	a := kadm.NewClient(c)
	switch op {
	case "create":
		x, e := a.CreateTopic(ctx, int32(n(3)), 1, nil, t)
		must(e)
		must(x.Err)
		emit(M{"topic": t, "partitions": n(3)})
	case "send", "automatic", "aligned":
		var items []json.RawMessage
		must(json.NewDecoder(os.Stdin).Decode(&items))
		for _, raw := range items {
			var m struct {
				Key  string `json:"order_id"`
				Part int32  `json:"partition"`
			}
			must(json.Unmarshal(raw, &m))
			r := &kgo.Record{Topic: t, Key: []byte(m.Key), Partition: m.Part, Value: raw}
			must(c.ProduceSync(ctx, r).FirstErr())
			emit(M{"topic": t, "key": m.Key, "partition": r.Partition, "offset": r.Offset, "body": raw})
		}
	case "offset":
		rr, e := a.FetchOffsets(ctx, name(3))
		must(e)
		part := int32(0)
		if len(os.Args) > 4 {
			part = int32(n(4))
		}
		x, ok := rr.Lookup(t, part)
		if ok {
			must(x.Err)
			emit(M{"committed": x.At})
		} else {
			emit(M{"committed": nil})
		}
	case "describe":
		g := name(3)
		r, e := a.DescribeGroups(ctx, g)
		must(e)
		v := r[g]
		must(v.Err)
		emit(M{"state": v.State, "protocol": v.Protocol, "members": len(v.Members)})
	case "mix":
		g := name(3)
		req := kmsg.NewPtrJoinGroupRequest()
		req.Group = g
		req.SessionTimeoutMillis = 3000
		req.RebalanceTimeoutMillis = 8000
		req.ProtocolType = "consumer"
		metadata := kmsg.NewConsumerMemberMetadata()
		metadata.Topics = []string{t}
		req.Protocols = []kmsg.JoinGroupRequestProtocol{{Name: "range", Metadata: metadata.AppendTo(nil)}}
		res, e := req.RequestWith(ctx, c)
		must(e)
		if res.ErrorCode == kerr.MemberIDRequired.Code {
			req.MemberID = res.MemberID
			res, e = req.RequestWith(ctx, c)
			must(e)
		}
		emit(M{"code": res.ErrorCode, "description": fmt.Sprint(kerr.ErrorForCode(res.ErrorCode))})
	default:
		panic("unsupported op")
	}
}
