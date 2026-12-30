// Package apperr is the error type for failures a person will read about.
//
// An Error carries a stable code for programs, a sentence for people and the
// cause for the log. Raw Go errors never reach the UI: at a boundary (an API
// answer, a download that failed) an error is turned into an *Error with From.
package apperr

import (
	"errors"
	"fmt"
	"strings"
)

// Code names a kind of failure. Codes are stable: the UI and tests match on
// them, so a code is never renamed once used.
type Code string

// Codes shared by the whole app. Packages define their own for their failures
// (a download's "range_ignored", a service's "token_needed").
const (
	Internal       Code = "internal"
	BadRequest     Code = "bad_request"
	Invalid        Code = "invalid"
	Unauthorized   Code = "unauthorized"
	CrossOrigin    Code = "cross_origin"
	NotFound       Code = "not_found"
	Conflict       Code = "conflict"
	Stale          Code = "stale"
	Busy           Code = "busy"
	TooLarge       Code = "too_large"
	NotJSON        Code = "not_json"
	ServiceError   Code = "service_error"
	Unreachable    Code = "unreachable"
	ServiceTimeout Code = "service_timeout"
)

// internalMessage is what people see for a bug; the cause goes to the log.
const internalMessage = "Something went wrong inside Model Grimoire. The details are in the log."

// Error is a failure with a code, a sentence for people and an optional cause.
type Error struct {
	Code    Code
	Message string // a sentence for people: what happened, and what to do
	Field   string // the input at fault, when there is one ("downloads.connections")
	Link    string // a service's page that helps (accept its terms, buy, wait), opened outside after asking
	Err     error  // the cause, for the log; never shown in the UI
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Err }

// New returns an error with a code and a sentence for people.
func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// Wrap returns an error with a code and a sentence for people, keeping err as
// the cause.
func Wrap(err error, code Code, message string) *Error {
	return &Error{Code: code, Message: message, Err: err}
}

// Invalidf reports bad input in one field.
func Invalidf(field, format string, args ...any) *Error {
	return &Error{Code: Invalid, Message: fmt.Sprintf(format, args...), Field: field}
}

// From finds the *Error in err's chain. An error without one is a bug as far
// as people are concerned: it becomes Internal, keeping err as the cause.
func From(err error) *Error {
	if err == nil {
		return nil
	}
	if e, ok := errors.AsType[*Error](err); ok {
		return e
	}
	return &Error{Code: Internal, Message: internalMessage, Err: err}
}

// CodeOf returns the code of the *Error in err's chain, or Internal.
func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	return From(err).Code
}

// Is reports whether err carries the code.
func Is(err error, code Code) bool {
	return err != nil && CodeOf(err) == code
}

// Part is a message as part of another sentence: its first letter lower case
// (but a name's), its full stop gone.
func Part(s string) string {
	s = strings.TrimSuffix(s, ".")
	if len(s) > 1 && s[0] >= 'A' && s[0] <= 'Z' && !(s[1] >= 'A' && s[1] <= 'Z') && !strings.HasPrefix(s, "Model Grimoire") &&
		!strings.HasPrefix(s, "Civitai") && !strings.HasPrefix(s, "Hugging") && !strings.HasPrefix(s, "ModelScope") {
		s = strings.ToLower(s[:1]) + s[1:]
	}
	return s
}

// MaxSaid is how much of a message an Activity entry or a plan's result
// keeps, in characters: a service's refusal may hold a name from outside, of
// any length (docs/security.md, "Outside content").
const MaxSaid = 300

// Said is a message as an entry or a result keeps it: one line, cut short.
func Said(message string) string {
	message = strings.Join(strings.Fields(message), " ")
	if r := []rune(message); len(r) > MaxSaid {
		message = string(r[:MaxSaid]) + "…"
	}
	return message
}
