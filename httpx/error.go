package httpx

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"slices"
)

// ErrorMediaType is the RFC 9457 media type used for JSON error responses.
const ErrorMediaType = "application/problem+json"

// FieldError describes a single parameter binding or validation failure.
type FieldError struct {
	Location string `json:"location"`
	Message  string `json:"message"`
}

// Error represents a structured HTTP error response serialized in RFC 9457
// Problem Details format. It implements the standard Go error interface and
// supports errors.Unwrap.
type Error struct {
	Type     string       `json:"type,omitzero"`
	Title    string       `json:"title"`
	Status   int          `json:"status"`
	Detail   string       `json:"detail,omitzero"`
	Instance string       `json:"instance,omitzero"`
	Errors   []FieldError `json:"errors,omitzero"`
	Cause    error        `json:"-"`
}

// NewError constructs an Error for the given HTTP error status code and public detail message.
// Status codes outside 400..599 are normalized to 500 Internal Server Error.
func NewError(status int, detail string) *Error {
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	title := http.StatusText(status)
	if title == "" {
		title = "HTTP Error"
	}
	return &Error{
		Title:  title,
		Status: status,
		Detail: detail,
	}
}

// BadRequest constructs a 400 Bad Request Error.
func BadRequest(detail string) *Error {
	return NewError(http.StatusBadRequest, detail)
}

// Unauthorized constructs a 401 Unauthorized Error.
func Unauthorized(detail string) *Error {
	return NewError(http.StatusUnauthorized, detail)
}

// Forbidden constructs a 403 Forbidden Error.
func Forbidden(detail string) *Error {
	return NewError(http.StatusForbidden, detail)
}

// NotFound constructs a 404 Not Found Error.
func NotFound(detail string) *Error {
	return NewError(http.StatusNotFound, detail)
}

// MethodNotAllowed constructs a 405 Method Not Allowed Error.
func MethodNotAllowed(detail string) *Error {
	return NewError(http.StatusMethodNotAllowed, detail)
}

// Conflict constructs a 409 Conflict Error.
func Conflict(detail string) *Error {
	return NewError(http.StatusConflict, detail)
}

// ContentTooLarge constructs a 413 Request Entity Too Large Error.
func ContentTooLarge(detail string) *Error {
	return NewError(http.StatusRequestEntityTooLarge, detail)
}

// UnsupportedMediaType constructs a 415 Unsupported Media Type Error.
func UnsupportedMediaType(detail string) *Error {
	return NewError(http.StatusUnsupportedMediaType, detail)
}

// UnprocessableEntity constructs a 422 Unprocessable Entity Error with optional field errors.
func UnprocessableEntity(detail string, errs ...FieldError) *Error {
	e := NewError(http.StatusUnprocessableEntity, detail)
	if len(errs) > 0 {
		e.Errors = slices.Clone(errs)
	}
	return e
}

// TooManyRequests constructs a 429 Too Many Requests Error.
func TooManyRequests(detail string) *Error {
	return NewError(http.StatusTooManyRequests, detail)
}

// InternalError constructs a 500 Internal Server Error that retains cause for
// server-side logging without exposing internal details to clients.
func InternalError(cause error) *Error {
	return &Error{
		Title:  http.StatusText(http.StatusInternalServerError),
		Status: http.StatusInternalServerError,
		Cause:  cause,
	}
}

// WriteError serializes err as an RFC 9457 application/problem+json response.
// If err wraps an *Error, its status, title, detail, and field errors are written;
// otherwise a safe 500 Internal Server Error response is written without leaking
// internal error details.
func WriteError(w http.ResponseWriter, req *http.Request, err error) {
	var httpErr *Error
	if target, ok := errors.AsType[*Error](err); ok && target != nil {
		httpErr = target
	} else {
		httpErr = InternalError(err)
	}
	writeError(w, req, httpErr, nil)
}

// Error returns a diagnostic string representation suitable for logs and tests.
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	msg := fmt.Sprintf("%d %s", e.Status, e.Title)
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	if e.Cause != nil {
		msg += " (" + e.Cause.Error() + ")"
	}
	return msg
}

// Unwrap returns the internal underlying error cause, if any.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// WithCause returns a copy of e with the underlying server-side error cause attached.
// Cause is never serialized into the JSON response sent to clients.
func (e *Error) WithCause(err error) *Error {
	cp := e.clone()
	cp.Cause = err
	return cp
}

// WithErrors returns a copy of e with the given field errors attached.
func (e *Error) WithErrors(errs ...FieldError) *Error {
	cp := e.clone()
	cp.Errors = append(cp.Errors, errs...)
	return cp
}

// WithType returns a copy of e with a custom problem type URI.
func (e *Error) WithType(uri string) *Error {
	cp := e.clone()
	cp.Type = uri
	return cp
}

// WithInstance returns a copy of e with a custom problem instance URI.
func (e *Error) WithInstance(uri string) *Error {
	cp := e.clone()
	cp.Instance = uri
	return cp
}

func (e *Error) clone() *Error {
	cp := *e
	if len(e.Errors) > 0 {
		cp.Errors = slices.Clone(e.Errors)
	}
	return &cp
}

func writeError(w http.ResponseWriter, req *http.Request, e *Error, opts json.Options) {
	if e == nil {
		e = InternalError(nil)
	}
	status := e.Status
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	normalized := *e
	normalized.Status = status
	if normalized.Title == "" {
		normalized.Title = http.StatusText(status)
		if normalized.Title == "" {
			normalized.Title = "HTTP Error"
		}
	}

	data, err := json.Marshal(&normalized, opts)
	if err != nil {
		data = []byte(`{"title":"Internal Server Error","status":500}`)
		status = http.StatusInternalServerError
	}

	w.Header().Set("Content-Type", ErrorMediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if req != nil && req.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}
