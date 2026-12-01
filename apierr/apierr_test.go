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
