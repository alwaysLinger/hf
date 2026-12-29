package web

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

// Principal identifies an authenticated subject within the application.
// Subject must be a stable, non-secret ID of at most 256 bytes.
type Principal struct {
	Subject string
	Scopes  []string
}

// Authenticator resolves a bearer token. Return ErrInvalidToken for a rejected
// credential. Other errors indicate an unavailable verifier. Implementations
// must be concurrency safe and respect cancellation.
type Authenticator func(context.Context, string) (Principal, error)

// ErrInvalidToken indicates a rejected, revoked or expired credential.
var ErrInvalidToken = errors.New("web: invalid bearer token")

type principalKey struct{}

// PrincipalFrom returns a snapshot of the identity attached by Bearer.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	p.Scopes = slices.Clone(p.Scopes)
	return p, ok
}

var bearerToken = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

func challenge(status int, value string) error {
	return WithErrorHeaders(&HTTPError{status, http.StatusText(status)}, http.Header{"Www-Authenticate": {value}})
}

// Bearer accepts a single Authorization header. Query parameters and request
// bodies never supply credentials. A nil authenticator fails route compilation.
func Bearer(resolve Authenticator) Middleware {
	if resolve == nil {
		return nil
	}
	return func(next Handler) Handler {
		return func(r *http.Request) (Response, error) {
			ctx := r.Context()
			if err := ctx.Err(); err != nil {
				return Response{}, err
			}
			values := r.Header.Values("Authorization")
			if len(values) == 0 {
				return Response{}, challenge(401, "Bearer")
			}
			if len(values) != 1 || strings.Contains(values[0], ",") {
				return Response{}, challenge(400, `Bearer error="invalid_request"`)
			}
			scheme, token, _ := strings.Cut(values[0], " ")
			if !strings.EqualFold(scheme, "Bearer") {
				return Response{}, challenge(401, "Bearer")
			}
			token = strings.TrimLeft(token, " ")
			if !bearerToken.MatchString(token) {
				return Response{}, challenge(401, `Bearer error="invalid_token"`)
			}
			p, err := resolve(ctx, token)
			if ctx.Err() != nil {
				return Response{}, ctx.Err()
			}
			// Do not expose a verifier's error (possibly including the credential)
			// to exception handlers, lifecycle observers, or logs.
			if err != nil && !errors.Is(err, ErrInvalidToken) {
				return Response{}, &HTTPError{503, "Service Unavailable"}
			}
			if err != nil || p.Subject == "" || len(p.Subject) > 256 || strings.TrimSpace(p.Subject) != p.Subject {
				return Response{}, challenge(401, `Bearer error="invalid_token"`)
			}
			p.Scopes = slices.Clone(p.Scopes)
			return next(r.WithContext(context.WithValue(ctx, principalKey{}, p)))
		}
	}
}

// RequireScopes requires every specified scope, with exact case-sensitive
// matching. Empty or malformed scope requirements fail route compilation.
func RequireScopes(scopes ...string) Middleware {
	if len(scopes) == 0 {
		return nil
	}
	for _, scope := range scopes {
		if scope == "" || strings.ContainsFunc(scope, func(r rune) bool {
			return r < 0x21 || r > 0x7e || r == '"' || r == '\\'
		}) {
			return nil
		}
	}
	required := slices.Clone(scopes)
	return func(next Handler) Handler {
		return func(r *http.Request) (Response, error) {
			if err := r.Context().Err(); err != nil {
				return Response{}, err
			}
			p, ok := r.Context().Value(principalKey{}).(Principal)
			if !ok {
				return Response{}, challenge(401, "Bearer")
			}
			for _, scope := range required {
				if !slices.Contains(p.Scopes, scope) {
					return Response{}, challenge(403, `Bearer error="insufficient_scope"`)
				}
			}
			return next(r)
		}
	}
}
