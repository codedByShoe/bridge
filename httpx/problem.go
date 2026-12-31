package httpx

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"slices"
)

// ProblemMediaType is the RFC 9457 media type for Problem Details JSON responses.
const ProblemMediaType = "application/problem+json"

// FieldError describes a single parameter binding or validation failure.
type FieldError struct {
	Location string `json:"location"`
	Message  string `json:"message"`
}

// Problem represents an RFC 9457 Problem Details HTTP error response.
// It implements the standard Go error interface and supports errors.Unwrap.
type Problem struct {
	Type     string       `json:"type,omitzero"`
	Title    string       `json:"title"`
	Status   int          `json:"status"`
	Detail   string       `json:"detail,omitzero"`
	Instance string       `json:"instance,omitzero"`
	Errors   []FieldError `json:"errors,omitzero"`
	Cause    error        `json:"-"`
}

// Error returns a diagnostic string representation suitable for logs and tests.
func (p *Problem) Error() string {
	if p == nil {
		return "<nil>"
	}
	msg := fmt.Sprintf("%d %s", p.Status, p.Title)
	if p.Detail != "" {
		msg += ": " + p.Detail
	}
	if p.Cause != nil {
		msg += " (" + p.Cause.Error() + ")"
	}
	return msg
}

// Unwrap returns the internal underlying error cause, if any.
func (p *Problem) Unwrap() error {
	if p == nil {
		return nil
	}
	return p.Cause
}

func (p *Problem) clone() *Problem {
	cp := *p
	if len(p.Errors) > 0 {
		cp.Errors = slices.Clone(p.Errors)
	}
	return &cp
}

// WithCause returns a copy of p with the underlying server-side error cause attached.
// Cause is never serialized into the JSON response sent to clients.
func (p *Problem) WithCause(err error) *Problem {
	cp := p.clone()
	cp.Cause = err
	return cp
}

// WithErrors returns a copy of p with the given field errors attached.
func (p *Problem) WithErrors(errs ...FieldError) *Problem {
	cp := p.clone()
	cp.Errors = append(cp.Errors, errs...)
	return cp
}

// WithType returns a copy of p with a custom problem type URI.
func (p *Problem) WithType(uri string) *Problem {
	cp := p.clone()
	cp.Type = uri
	return cp
}

// WithInstance returns a copy of p with a custom problem instance URI.
func (p *Problem) WithInstance(uri string) *Problem {
	cp := p.clone()
	cp.Instance = uri
	return cp
}

// NewProblem constructs a Problem for the given HTTP error status code and public detail message.
// Status codes outside 400..599 are normalized to 500 Internal Server Error.
func NewProblem(status int, detail string) *Problem {
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	title := http.StatusText(status)
	if title == "" {
		title = "HTTP Error"
	}
	return &Problem{
		Title:  title,
		Status: status,
		Detail: detail,
	}
}

// BadRequest constructs a 400 Bad Request Problem.
func BadRequest(detail string) *Problem {
	return NewProblem(http.StatusBadRequest, detail)
}

// Unauthorized constructs a 401 Unauthorized Problem.
func Unauthorized(detail string) *Problem {
	return NewProblem(http.StatusUnauthorized, detail)
}

// Forbidden constructs a 403 Forbidden Problem.
func Forbidden(detail string) *Problem {
	return NewProblem(http.StatusForbidden, detail)
}

// NotFound constructs a 404 Not Found Problem.
func NotFound(detail string) *Problem {
	return NewProblem(http.StatusNotFound, detail)
}

// MethodNotAllowed constructs a 405 Method Not Allowed Problem.
func MethodNotAllowed(detail string) *Problem {
	return NewProblem(http.StatusMethodNotAllowed, detail)
}

// Conflict constructs a 409 Conflict Problem.
func Conflict(detail string) *Problem {
	return NewProblem(http.StatusConflict, detail)
}

// ContentTooLarge constructs a 413 Content Too Large Problem.
func ContentTooLarge(detail string) *Problem {
	return NewProblem(http.StatusRequestEntityTooLarge, detail)
}

// UnsupportedMediaType constructs a 415 Unsupported Media Type Problem.
func UnsupportedMediaType(detail string) *Problem {
	return NewProblem(http.StatusUnsupportedMediaType, detail)
}

// UnprocessableEntity constructs a 422 Unprocessable Entity Problem with optional field errors.
func UnprocessableEntity(detail string, errs ...FieldError) *Problem {
	p := NewProblem(http.StatusUnprocessableEntity, detail)
	if len(errs) > 0 {
		p.Errors = slices.Clone(errs)
	}
	return p
}

// TooManyRequests constructs a 429 Too Many Requests Problem.
func TooManyRequests(detail string) *Problem {
	return NewProblem(http.StatusTooManyRequests, detail)
}

// InternalError constructs a 500 Internal Server Error Problem that retains cause
// for server-side logging without exposing internal details to clients.
func InternalError(cause error) *Problem {
	return &Problem{
		Title:  http.StatusText(http.StatusInternalServerError),
		Status: http.StatusInternalServerError,
		Cause:  cause,
	}
}

func writeProblem(w http.ResponseWriter, req *http.Request, p *Problem, opts json.Options) {
	if p == nil {
		p = InternalError(nil)
	}
	status := p.Status
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	normalized := *p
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

	w.Header().Set("Content-Type", ProblemMediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if req != nil && req.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}
