package otlp

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// OTLP/HTTP JSON encodes identifiers as hex, enums as integers and
// nanoseconds as decimal strings. Keep a narrow, explicit wire projection.
type request struct {
	Resources []resourceSpans `json:"resourceSpans"`
}

type resourceSpans struct {
	Resource wireResource `json:"resource"`
	Scopes   []scopeSpans `json:"scopeSpans"`
}

type wireResource struct {
	Attributes []field `json:"attributes"`
}

type scopeSpans struct {
	Spans []span `json:"spans"`
}

type field struct {
	Key   string      `json:"key"`
	Value stringValue `json:"value"`
}

type stringValue struct {
	String string `json:"stringValue"`
}

type span struct {
	TraceID    string  `json:"traceId"`
	SpanID     string  `json:"spanId"`
	Parent     string  `json:"parentSpanId,omitempty"`
	Flags      uint32  `json:"flags"`
	Name       string  `json:"name"`
	Kind       int     `json:"kind"`
	Start      int64   `json:"startTimeUnixNano,string"`
	End        int64   `json:"endTimeUnixNano,string"`
	Attributes []field `json:"attributes"`
	Status     status  `json:"status"`
}

type status struct {
	Code int `json:"code"`
}

var identifier = regexp.MustCompile("^[A-Za-z0-9_.:-]{1,128}$")

func service(s sdktrace.ReadOnlySpan) string {
	if r := s.Resource(); r != nil {
		v, ok := r.Set().Value("service.name")
		if ok && v.Type() == attribute.STRING && identifier.MatchString(v.AsString()) {
			return v.AsString()
		}
	}
	return "unknown_service"
}

func project(s sdktrace.ReadOnlySpan) span {
	sc := s.SpanContext()
	p := span{
		TraceID: sc.TraceID().String(), SpanID: sc.SpanID().String(),
		Flags: uint32(sc.TraceFlags()), Kind: int(s.SpanKind()),
		Start: s.StartTime().UnixNano(), End: s.EndTime().UnixNano(),
	}
	if parent := s.Parent(); parent.IsValid() {
		p.Parent = parent.SpanID().String()
		p.Flags |= 1 << 8 // parent locality known
		if parent.IsRemote() {
			p.Flags |= 1 << 9
		}
	}
	// SDK error=1/ok=2, OTLP error=2/ok=1.
	switch s.Status().Code {
	case codes.Error:
		p.Status.Code = 2
	case codes.Ok:
		p.Status.Code = 1
	}
	// Neither arbitrary span names nor error descriptions are safe labels.
	role, rid := "other", ""
	for _, kv := range s.Attributes() {
		if kv.Value.Type() != attribute.STRING {
			continue
		}
		v := kv.Value.AsString()
		switch kv.Key {
		case "hf.role":
			switch v {
			case "http", "server", "client", "attempt", "sql", "redis", "producer", "consumer", "config":
				role = v
			}
		case "hf.request_id":
			if identifier.MatchString(v) {
				rid = v
			}
		}
	}
	p.Name = "hf." + role
	p.Attributes = []field{{"hf.role", stringValue{role}}}
	if rid != "" {
		p.Attributes = append(p.Attributes, field{"hf.request_id", stringValue{rid}})
	}
	return p
}

func encode(ctx context.Context, batch []sdktrace.ReadOnlySpan) ([]byte, error) {
	if len(batch) > 4096 {
		return nil, errors.New("otlp: batch exceeds 4096 spans")
	}
	index := make(map[string]int)
	var out request
	for _, s := range batch {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if s == nil || !s.SpanContext().IsValid() || s.StartTime().UnixNano() < 0 || s.EndTime().UnixNano() < s.StartTime().UnixNano() {
			return nil, errors.New("otlp: invalid span")
		}
		if !s.SpanContext().IsSampled() {
			continue
		}
		name := service(s)
		i, ok := index[name]
		if !ok {
			i = len(out.Resources)
			index[name] = i
			out.Resources = append(out.Resources, resourceSpans{
				Resource: wireResource{[]field{{"service.name", stringValue{name}}}},
				Scopes:   []scopeSpans{{}},
			})
		}
		group := &out.Resources[i].Scopes[0]
		group.Spans = append(group.Spans, project(s))
	}
	if len(out.Resources) == 0 {
		return nil, nil
	}
	return json.Marshal(out)
}
