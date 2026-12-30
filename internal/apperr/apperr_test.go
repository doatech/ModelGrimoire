package apperr

import (
	"errors"
	"fmt"
	"testing"
)

func TestFromFindsWrappedError(t *testing.T) {
	inner := New(NotFound, "No model with that id.")
	err := fmt.Errorf("loading model 7: %w", inner)
	got := From(err)
	if got != inner {
		t.Fatalf("From = %v, want the wrapped *Error", got)
	}
	if CodeOf(err) != NotFound || !Is(err, NotFound) {
		t.Fatalf("CodeOf = %q", CodeOf(err))
	}
}

func TestFromTurnsPlainErrorsIntoInternal(t *testing.T) {
	cause := errors.New("disk on fire")
	got := From(cause)
	if got.Code != Internal {
		t.Fatalf("code = %q, want internal", got.Code)
	}
	if got.Message == "" || got.Message == cause.Error() {
		t.Fatalf("message %q should be a sentence for people, not the cause", got.Message)
	}
	if !errors.Is(got, cause) {
		t.Fatal("the cause should stay in the chain for the log")
	}
}

func TestNilStaysNil(t *testing.T) {
	if From(nil) != nil || CodeOf(nil) != "" || Is(nil, Internal) {
		t.Fatal("nil error should have no code")
	}
}

func TestInvalidfNamesTheField(t *testing.T) {
	err := Invalidf("downloads.connections", "Connections must be between %d and %d.", 1, 64)
	if err.Code != Invalid || err.Field != "downloads.connections" || err.Message != "Connections must be between 1 and 64." {
		t.Fatalf("got %+v", err)
	}
}

func TestErrorStringIncludesCause(t *testing.T) {
	err := Wrap(errors.New("EOF"), ServiceError, "Civitai answered with something unreadable.")
	want := "service_error: Civitai answered with something unreadable.: EOF"
	if err.Error() != want {
		t.Fatalf("Error() = %q, want %q", err.Error(), want)
	}
}
