package nats

import "strings"

// A star consumes one token. A final greater-than consumes one or more.
func matches(filter, subject string) bool {
	if strings.ContainsAny(subject, "*> \t\r\n\x00") {
		return false
	}
	parts := strings.Split(subject, ".")
	for _, token := range parts {
		if token == "" {
			return false
		}
	}
	pattern := strings.Split(filter, ".")
	for i, token := range pattern {
		if i >= len(parts) {
			return false
		}
		if token == ">" {
			return i == len(pattern)-1
		}
		if token != "*" && token != parts[i] {
			return false
		}
	}
	return len(parts) == len(pattern)
}
