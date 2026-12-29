package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"github.com/redis/go-redis/v9"
	"github.com/robfig/cron/v3"
	"os"
	"strconv"
	"strings"
	"time"
)

var parser = cron.NewParser(cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

func check(e error) {
	if e != nil {
		panic(e)
	}
}
func emit(x any) { check(json.NewEncoder(os.Stdout).Encode(x)) }

const layout = "2006-01-02T15:04:05-07:00"

// Tick returns candidate timestamps within one real minute. Compatibility mode
// adds day-of-month AND weekday and preserves numeric seconds-list multiplicity.
func Tick(spec string, start time.Time, compat bool) []string {
	if start.Second() != 0 || start.Nanosecond() != 0 {
		panic("start on minute boundary")
	}
	sched, err := parser.Parse(spec)
	if err != nil {
		return nil
	}
	fields := strings.Fields(spec)
	s := sched.(*cron.SpecSchedule)
	s.Location = start.Location()
	result := []string{}
	if compat && (s.Dom&(1<<start.Day()) == 0 || s.Dow&(1<<start.Weekday()) == 0) {
		return result
	}
	t := start.Add(-time.Second)
	for {
		t = s.Next(t)
		if t.IsZero() || !t.Before(start.Add(time.Minute)) {
			break
		}
		result = append(result, t.Format(layout))
	}
	if compat && len(result) > 0 && len(fields) == 6 && strings.Contains(fields[0], ",") {
		list := []string{}
		for _, v := range strings.Split(fields[0], ",") {
			second, e := strconv.Atoi(v)
			if e != nil {
				return nil
			} // Reject mixed ranges/lists outside the selected subset.
			list = append(list, start.Add(time.Duration(second)*time.Second).Format(layout))
		}
		return list
	}
	return result
}
func parse() {
	raw, err := os.ReadFile("cases.json")
	check(err)
	var samples [][4]string
	check(json.Unmarshal(raw, &samples))
	obs := map[string]map[string][]string{"native": {}, "compatible": {}}
	for _, r := range samples {
		utc, e := time.Parse(time.RFC3339, r[2])
		check(e)
		l, e := time.LoadLocation(r[3])
		check(e)
		obs["native"][r[0]] = Tick(r[1], utc.In(l), false)
		obs["compatible"][r[0]] = Tick(r[1], utc.In(l), true)
	}
	emit(obs)
}

var release = redis.NewScript("if redis.call('get',KEYS[1]) == ARGV[1] then return redis.call('del',KEYS[1]) end return 0")
var refresh = redis.NewScript("if redis.call('get',KEYS[1]) == ARGV[1] then return redis.call('pexpire',KEYS[1],ARGV[2]) end return 0")

type lease struct {
	client     *redis.Client
	key, token string
}

func (l lease) acquire(ctx context.Context, ttl time.Duration) bool {
	ok, e := l.client.SetNX(ctx, l.key, l.token, ttl).Result()
	check(e)
	return ok
}
func (l lease) renew(ctx context.Context, ttl time.Duration) bool {
	v, e := refresh.Run(ctx, l.client, []string{l.key}, l.token, ttl.Milliseconds()).Int()
	check(e)
	return v == 1
}
func (l lease) unlock(ctx context.Context) bool {
	v, e := release.Run(ctx, l.client, []string{l.key}, l.token).Int()
	check(e)
	return v == 1
}
func main() {
	if os.Args[1] == "parse" {
		parse()
		return
	}
	key := os.Args[2]
	if !strings.HasPrefix(key, "m4lab-") && !strings.HasPrefix(key, "framework/crontab-") {
		panic("bad prefix")
	}
	r := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16379", Protocol: 2, MaxRetries: -1})
	defer r.Close()
	ctx := context.Background()
	l := lease{r, key, rand.Text()}
	ttl, e := strconv.Atoi(os.Args[3])
	check(e)
	owned := l.acquire(ctx, time.Duration(ttl)*time.Millisecond)
	emit(map[string]any{"acquired": owned, "key": key})
	if !owned {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		switch sc.Text() {
		case "check":
			v, e := r.Get(ctx, key).Result()
			if e != nil && e != redis.Nil {
				panic(e)
			}
			emit(map[string]bool{"same_owner": v == l.token, "exists": e == nil})
		case "renew":
			emit(map[string]bool{"renewed": l.renew(ctx, 10*time.Second)})
		case "release":
			ok := l.unlock(ctx)
			n, e := r.Exists(ctx, key).Result()
			check(e)
			emit(map[string]bool{"released": ok, "exists": n != 0})
			return
		default:
			panic(fmt.Errorf("unknown command"))
		}
	}
	check(sc.Err())
}
