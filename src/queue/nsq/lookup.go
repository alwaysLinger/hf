package nsq

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
)

// NewWithLookupd discovers nsqd subscriptions via trusted lookupd HTTP
// addresses (host:port). Publish still targets cfg.Address, without replay
// to another node when the outcome of a send is unknown.
func NewWithLookupd(cfg Config, addresses []string, interval time.Duration) (*Driver, error) {
	if len(addresses) == 0 || interval < 10*time.Millisecond || interval > 5*time.Minute {
		return nil, errors.New("nsq: invalid lookupd addresses or polling interval")
	}
	seen := make(map[string]bool, len(addresses))
	for _, addr := range addresses {
		host, port, err := net.SplitHostPort(addr)
		n, parseErr := strconv.ParseUint(port, 10, 16)
		if err != nil || host == "" || strings.ContainsAny(host, "/?#@ \t\r\n\x00") || parseErr != nil || n == 0 || seen[addr] {
			return nil, errors.New("nsq: require distinct lookupd HTTP host:port addresses")
		}
		seen[addr] = true
	}
	d, err := New(cfg)
	if err != nil {
		return nil, err
	}
	d.lookup = append([]string(nil), addresses...)
	d.interval = interval
	return d, nil
}
