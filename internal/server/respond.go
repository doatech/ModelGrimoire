package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/query"
)

// status maps the shared codes to HTTP statuses. Codes packages add for their
// own failures ("token_needed", "range_ignored") mean "not possible now": 409.
var status = map[apperr.Code]int{
	apperr.Internal:       http.StatusInternalServerError,
	apperr.BadRequest:     http.StatusBadRequest,
	apperr.Invalid:        http.StatusBadRequest,
	apperr.Unauthorized:   http.StatusUnauthorized,
	apperr.CrossOrigin:    http.StatusForbidden,
	apperr.NotFound:       http.StatusNotFound,
	apperr.Conflict:       http.StatusConflict,
	apperr.Stale:          http.StatusConflict,
	apperr.Busy:           http.StatusConflict,
	apperr.TooLarge:       http.StatusRequestEntityTooLarge,
	apperr.NotJSON:        http.StatusUnsupportedMediaType,
	apperr.ServiceError:   http.StatusBadGateway,
	apperr.Unreachable:    http.StatusServiceUnavailable,
	apperr.ServiceTimeout: http.StatusGatewayTimeout,
}

func statusOf(code apperr.Code) int {
	if s, ok := status[code]; ok {
		return s
	}
	return http.StatusConflict
}

type errorBody struct {
	Error struct {
		Code    apperr.Code `json:"code"`
		Message string      `json:"message"`
		Field   string      `json:"field,omitempty"`
		Link    string      `json:"link,omitempty"`
		At      *errorAt    `json:"at,omitempty"`
	} `json:"error"`
}

// errorAt is where a query goes wrong, in UTF-16 units as the page counts.
type errorAt struct {
	Start  int `json:"start"`
	Length int `json:"length"`
}

// writeQueryError answers a query that can't be read: 400 invalid, saying
// where (docs/api.md, "Errors").
func writeQueryError(w http.ResponseWriter, field string, e *query.Error) {
	var b errorBody
	b.Error.Code, b.Error.Message, b.Error.Field = apperr.Invalid, e.Message, field
	b.Error.At = &errorAt{Start: e.Start, Length: e.Length}
	writeJSON(w, http.StatusBadRequest, b)
}

func writeError(w http.ResponseWriter, e *apperr.Error) {
	var b errorBody
	b.Error.Code, b.Error.Message, b.Error.Field, b.Error.Link = e.Code, e.Message, e.Field, e.Link
	writeJSON(w, statusOf(e.Code), b)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func ok(w http.ResponseWriter, v any) error {
	writeJSON(w, http.StatusOK, v)
	return nil
}

// decode reads one JSON object from the request body into v. Unknown fields,
// trailing data and bodies over the route's limit are refused.
func decode(r *http.Request, v any) error {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		return apperr.New(apperr.NotJSON, "The request body must be JSON.")
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
			return apperr.New(apperr.TooLarge, "The request is too large.")
		}
		if errors.Is(err, os.ErrDeadlineExceeded) { // guard's time for a body
			return apperr.New(apperr.BadRequest, "The request took too long to arrive. Try again.")
		}
		return apperr.Wrap(err, apperr.BadRequest, "The request body isn't valid JSON for this request: "+err.Error())
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return apperr.New(apperr.BadRequest, "The request body has more than one JSON value.")
	}
	return nil
}
