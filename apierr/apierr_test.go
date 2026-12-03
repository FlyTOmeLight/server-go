package apierr

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
)

func TestAPIErrorHelpers(t *testing.T) {
	base := NewInvalidParameter("bad input")
	if !IsStatusCode(base, http.StatusBadRequest) || !IsCode(base, "InvalidParameter") {
		t.Fatalf("unexpected error metadata: %#v", base)
	}
	wrapped := Wrap(base, "step:")
	if !errors.Is(wrapped, base) || !IsCode(wrapped, "InvalidParameter") {
		t.Fatalf("wrapped error lost identity: %v", wrapped)
	}
	internal := fmt.Errorf("secret detail: %w", ErrorInternalError)
	if n := Normalize(internal, false); n.Message != ErrorInternalError.Error() {
		t.Fatalf("non-debug exposed detail: %s", n.Message)
	}
	if n := Normalize(internal, true); n.Message != internal.Error() {
		t.Fatalf("debug lost detail: %s", n.Message)
	}
}

func TestNormalizeRedactsInternalMessages(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		hide bool
	}{
		{name: "custom 500", err: NewError(500, "CustomCode", "secret"), hide: true},
		{name: "unspecified status", err: NewError(0, "CustomCode", "secret"), hide: true},
		{name: "wrapped unavailable", err: Wrap(NewError(503, "Unavailable", "dependency detail"), "connect"), hide: true},
		{name: "wrapped unspecified status", err: WithMessage(NewError(0, "Unavailable", ""), "dependency detail"), hide: true},
		{name: "internal error code", err: NewError(502, "InternalError", "dependency detail"), hide: true},
		{name: "public unavailable", err: NewError(503, "IdempotenceUnavailable", "controller is not configured"), hide: false},
		{name: "public overload", err: NewError(503, "ServiceUnavailable", "concurrent request limit reached")},
		{name: "wrapped client error", err: Wrap(NewError(400, "BadInput", "invalid field"), "request"), hide: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := tc.err.Error()
			if tc.hide {
				want = ErrorInternalError.Error()
			}
			if got := Normalize(tc.err, false); got.Message != want || !errors.Is(got, tc.err) {
				t.Fatalf("release normalization = %#v, want message %q with original cause", got, want)
			}
			if got := Normalize(tc.err, true); got.Message != tc.err.Error() {
				t.Fatalf("debug normalization = %q, want %q", got.Message, tc.err.Error())
			}
		})
	}
}

func TestIdempotentParameterMismatchStatus(t *testing.T) {
	if !IsStatusCode(ErrorIdempotentParameterMismatch, http.StatusConflict) {
		t.Fatalf("unexpected sentinel: %#v", ErrorIdempotentParameterMismatch)
	}
}
