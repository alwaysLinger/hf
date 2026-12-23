package adapter

import "testing"

func TestHTTPBoundary(t *testing.T) {
	boundary(t, bind, "before,action:first:marked,after,before,action:second:marked,after,action:third:unmarked")
}
