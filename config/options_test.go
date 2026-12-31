package config_test

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/config"
)

type retryOptions struct {
	Limit uint8         `config:"limit"`
	Delay time.Duration `config:"delay"`
}

type mailOptions struct {
	Name  string       `config:"name"`
	Async bool         `config:"async"`
	Retry retryOptions `config:"retry"`
}

func TestM17OptionsDecode(t *testing.T) {
	dir := t.TempDir()
	putProfile(t, dir, "app", `{"components":{"mail":{"name":"mail","async":true,"retry":{"limit":3,"delay":"1s"}}}}`)
	putProfile(t, dir, "prod", `{"components":{"mail":{"retry":{"delay":"250ms"}}}}`)
	values, err := config.LoadProfile(nil, dir, "prod", func(key string) (string, bool) {
		return "5", key == "HF_CFG__COMPONENTS__MAIL__RETRY__LIMIT"
	})
	if err != nil {
		t.Fatal(err)
	}
	r := config.New(values)
	first, err := config.Decode[mailOptions](r, "components.mail")
	if err != nil || *first != (mailOptions{"mail", true, retryOptions{5, 250 * time.Millisecond}}) {
		t.Fatal(first, err)
	}
	r.Set("components.mail.retry.delay", time.Second)
	second, err := config.Decode[mailOptions](r, "components.mail")
	if err != nil || second.Retry.Delay != time.Second || first.Retry.Delay != 250*time.Millisecond {
		t.Fatal("options snapshot changed", err)
	}
	t.Log("profile, nested options, typed overrides and independent snapshots verified")
}

func expectOptionsError[T any](t *testing.T, r *config.Repository, path, wantPath string) *config.OptionsError {
	t.Helper()
	v, err := config.Decode[T](r, path)
	var detail *config.OptionsError
	if v != nil || !errors.Is(err, config.ErrInvalidOptions) || !errors.As(err, &detail) ||
		detail.Path != wantPath || detail.Reason == "" {
		t.Fatalf("expected typed error at %q, got %v", wantPath, err)
	}
	if strings.Contains(fmt.Sprintf("%s %+v %#v", err, err, err), "private") {
		t.Fatal("options diagnostic leaked input")
	}
	return detail
}

type optionValue[T any] struct {
	Value T `config:"value"`
}

func optionsTree(raw any) *config.Repository {
	return config.New(map[string]any{"app": map[string]any{"value": raw}})
}

func TestM17OptionsTypes(t *testing.T) {
	for _, raw := range []any{nil, "private", true, 1.0, -1, 256, uint64(256), time.Second} {
		expectOptionsError[optionValue[uint8]](t, optionsTree(raw), "app", "app.value")
	}
	for _, raw := range []any{128, -129, uint64(math.MaxUint64)} {
		expectOptionsError[optionValue[int8]](t, optionsTree(raw), "app", "app.value")
	}
	for _, raw := range []any{"private", 1000, int64(time.Second)} {
		expectOptionsError[optionValue[time.Duration]](t, optionsTree(raw), "app", "app.value")
	}
	for _, raw := range []any{math.NaN(), math.Inf(1), math.MaxFloat64, 1} {
		expectOptionsError[optionValue[float32]](t, optionsTree(raw), "app", "app.value")
	}
	expectOptionsError[optionValue[bool]](t, optionsTree("true"), "app", "app.value")
	expectOptionsError[optionValue[string]](t, optionsTree("private\xff"), "app", "app.value")
	expectOptionsError[optionValue[any]](t, optionsTree("private"), "app", "app.value")
	u, ue := config.Decode[optionValue[uint64]](optionsTree(uint64(math.MaxUint64)), "app")
	i, ie := config.Decode[optionValue[int8]](optionsTree(uint8(127)), "app")
	f, fe := config.Decode[optionValue[float32]](optionsTree(0.5), "app")
	if ue != nil || ie != nil || fe != nil || u.Value != math.MaxUint64 || i.Value != 127 || f.Value != 0.5 {
		t.Fatal("in-range scalar conversions failed", ue, ie, fe)
	}
	t.Log("integer boundaries, invalid durations and implicit conversions checked")
}

func TestM17OptionsSchema(t *testing.T) {
	r := optionsTree("private")
	expectOptionsError[retryOptions](t, nil, "app", "app")
	expectOptionsError[retryOptions](t, r, "missing", "missing")
	expectOptionsError[*retryOptions](t, r, "app", "app")
	expectOptionsError[struct{ Value string }](t, r, "app", "app")
	expectOptionsError[struct {
		Value string `config:"bad__key"`
	}](t, r, "app", "app")
	expectOptionsError[struct {
		A, B string `config:"value"`
	}](t, r, "app", "app")
	expectOptionsError[struct{ value string }](t, r, "app", "app")
	for _, path := range []string{"", "app..name", "*.private", "private\n"} {
		expectOptionsError[mailOptions](t, r, path, "")
	}
	r.Set("app.value", map[string]any{"limit": 1})
	expectOptionsError[optionValue[retryOptions]](t, r, "app", "app.value.delay")
	r.Set("app.value.delay", "2s")
	r.Set("app.value.private_key", "private")
	detail := expectOptionsError[optionValue[retryOptions]](t, r, "app", "app.value")
	if detail.Reason != "unknown field" {
		t.Fatal(detail)
	}
	t.Log("invalid schemas, missing fields and unexpected keys rejected")
}

var errPolicy = errors.New("private policy")

type policyOptions struct {
	Mode string `config:"mode"`
}

func (p *policyOptions) Validate() error {
	switch p.Mode {
	case "ok":
		p.Mode = "validated"
		return nil
	case "panic":
		panic("private panic")
	default:
		return fmt.Errorf("private: %w", errPolicy)
	}
}

func TestM17OptionsValidation(t *testing.T) {
	r := new(config.Repository)
	r.Set("policy.mode", "private")
	detail := expectOptionsError[policyOptions](t, r, "policy", "policy")
	if !errors.Is(detail, errPolicy) || errors.Unwrap(detail) != nil {
		t.Fatal("validator error must remain identifiable without revealing its message")
	}
	r.Set("policy.mode", "panic")
	expectOptionsError[policyOptions](t, r, "policy", "policy")
	r.Set("policy.mode", "ok")
	v, err := config.Decode[policyOptions](r, "policy")
	if err != nil || v.Mode != "validated" || r.Get("policy.mode", "") != "ok" {
		t.Fatal(v, err)
	}
	t.Log("Validate ran once, sentinel retained, input and panic text redacted")
}

func TestDecodeBeyondMountDepth(t *testing.T) {
	// A repository assembled in memory is not constrained by the file mount limit.
	path := strings.Repeat("app.", 32) + "options"
	var repo config.Repository
	repo.Set(path+".value", "live")
	got, err := config.Decode[optionValue[string]](&repo, path)
	if err != nil || got.Value != "live" {
		t.Fatalf("decoded %v, err=%v", got, err)
	}
}
