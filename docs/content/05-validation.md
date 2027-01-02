---
slug: validation
title: Validation
section: The Basics
package: httpx
order: 5
description: Validate incoming request parameters and JSON bodies using plain, compiler-checked Go code instead of reflection tag DSLs.
---

## Why Plain Go Validation?

Many Go validation libraries encode domain constraints inside string struct tags (`validate:"required_without=Phone,omitempty,gte=1,lte=120,alphanum"`). While terse for toy examples, string-based validation DSLs break down quickly in real projects:

- **Compiler Blindness**: Renaming a sibling field or mistyping a tag rule compiles cleanly and fails only at runtime.
- **Agent Hallucinations**: AI agents frequently invent non-existent tag validators or subtle cross-field tag syntax from other ecosystems.
- **Cross-Field Friction**: Real business rules—*"end date must be after start date"* or *"discount code is required when tier is promotional"*—are trivial in Go `if` statements and painful in struct tags.

In `httpx`, validation is **100% ordinary Go code** implementing a single interface:

```go
type Validatable interface {
	Validate(v *Validator)
}
```

## Implementing `Validatable`

Add a `Validate(v *httpx.Validator)` method to your input struct (value or pointer receiver). Validation runs **only after all input parameters and JSON bodies have parsed cleanly**, so you never waste effort validating half-parsed zero values:

```go title="internal/bookings/validation.go"
type CreateBookingInput struct {
	Body struct {
		RoomID    int64     `json:"room_id"`
		GuestName string    `json:"guest_name"`
		StartsAt  time.Time `json:"starts_at"`
		EndsAt    time.Time `json:"ends_at"`
		Guests    int       `json:"guests"`
	}
}

func (in *CreateBookingInput) Validate(v *httpx.Validator) {
	b := in.Body

	v.Check(b.RoomID > 0, "body.room_id", "must be a positive room ID")
	v.Check(len(strings.TrimSpace(b.GuestName)) >= 2, "body.guest_name", "must be at least 2 characters")
	v.Check(!b.StartsAt.IsZero(), "body.starts_at", "start time is required")
	v.Check(b.EndsAt.After(b.StartsAt), "body.ends_at", "end time must be after start time")
	v.Checkf(b.Guests >= 1 && b.Guests <= 12, "body.guests", "must be between %d and %d guests", 1, 12)
}
```

## The `Validator` API

`*httpx.Validator` accumulates every failing check so your API returns **all** validation errors in one response rather than stopping at the first error:

| Method | Behavior |
| :--- | :--- |
| `v.Check(ok, location, message)` | Records a `FieldError` at `location` when `ok` is `false`. |
| `v.Checkf(ok, location, format, args...)` | Records a `fmt.Sprintf`-formatted `FieldError` when `ok` is `false`. |
| `v.AddError(location, message)` | Appends a `FieldError` unless an identical `(location, message)` pair was already recorded. |
| `v.HasErrors()` | Reports whether at least one error has been recorded so far. |
| `v.Errors()` | Returns a cloned `[]httpx.FieldError` slice. |

> [!TIP]
> Use consistent dotted locations matching parameter sources—such as `"body.email"`, `"body.items[0].quantity"`, `"query.since"`, or `"header.X-Workspace"`—so frontend forms can map errors directly onto input fields.

## Domain Body Struct Validation

Often a reusable request payload struct (such as `AddressPayload` or `CreateInvoiceBody`) is shared across multiple endpoints. If the `Body` type itself implements `httpx.Validatable`, `httpx` invokes it automatically—and if *both* the outer `Input` struct and `Body` struct implement `Validatable`, errors from both are merged seamlessly:

```go title="Reusable Body Validation"
type PasswordChangeBody struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (b *PasswordChangeBody) Validate(v *httpx.Validator) {
	v.Check(b.CurrentPassword != "", "body.current_password", "current password is required")
	v.Check(len(b.NewPassword) >= 12, "body.new_password", "must be at least 12 characters")
	v.Check(b.NewPassword != b.CurrentPassword, "body.new_password", "must differ from current password")
}

type ChangePasswordInput struct {
	UserID int64 `path:"id"`
	Body   PasswordChangeBody
}
```

When `Body` is an optional pointer (`Body *PasswordChangeBody`), `httpx` automatically skips calling `Body.Validate` when the client omits the request body (`in.Body == nil`), and runs it whenever a body is supplied.

For tri-state `httpx.Patch[T]` fields on `PATCH` payloads, guard domain checks with `HasValue()` so omitted (`{}`) and explicit `null` payloads pass cleanly while concrete values report `422` field errors at their exact JSON location:

```go title="Validating httpx.Patch[T] Fields"
type UpdateLeaseBody struct {
	ExpiresAt httpx.Patch[string] `json:"expires_at,omitzero"`
}

func (b *UpdateLeaseBody) Validate(v *httpx.Validator) {
	if b.ExpiresAt.HasValue() {
		ts, err := time.Parse(time.RFC3339, b.ExpiresAt.Value)
		v.Check(err == nil && ts.After(time.Now()), "body.expires_at", "must be a future RFC 3339 timestamp")
	}
}
```

## Composing Embedded Validators

When an input struct embeds one or more exported `Validatable` mixins (such as `httpx.Pagination` and a shared `FilterMixin`), `httpx` automatically runs each embedded mixin's `Validate(v)`—both when the outer struct has no `Validate` method (even across multiple embedded structs where Go cancels out promoted selectors) *and* when the outer struct defines its own `Validate` method for endpoint-specific filters!

To customize pagination's upper bound on a specific route, call `in.Pagination.ValidateMax(v, customMax)` inside your outer `Validate` method (`Pagination.Validate` automatically skips the default `500` bound check once `ValidateMax` has run):

```go title="Composing Pagination with Custom Checks"
type ListAuditLogsInput struct {
	httpx.Pagination
	Severity string `query:"severity" default:"all"`
}

func (in *ListAuditLogsInput) Validate(v *httpx.Validator) {
	in.Pagination.ValidateMax(v, 250)

	switch in.Severity {
	case "all", "info", "warn", "error":
	default:
		v.AddError("query.severity", "must be one of: all, info, warn, error")
	}
}
```

Because `Validator.AddError` deduplicates identical `(location, message)` pairs, even if an outer `Input.Validate(v)` manually calls `in.Body.Validate(v)` on a `Validatable` body struct, field errors are never duplicated.

## `422 Unprocessable Entity` Response Format

Whenever `v.HasErrors()` is true, `httpx` short-circuits before executing your handler and returns a structured `*httpx.Error` response (`application/problem+json`) with HTTP status `422 Unprocessable Entity`:

```json title="HTTP/1.1 422 Unprocessable Entity (application/problem+json)"
{
  "title": "Unprocessable Entity",
  "status": 422,
  "detail": "validation failed",
  "errors": [
    {
      "location": "body.ends_at",
      "message": "end time must be after start time"
    },
    {
      "location": "body.guests",
      "message": "must be between 1 and 12 guests"
    }
  ]
}
```

> [!NOTE]
> Notice the clean distinction between `400 Bad Request` and `422 Unprocessable Entity`: syntactically malformed requests (invalid JSON, non-numeric query integers, missing `required:"true"` headers, or unknown JSON keys) produce `400 Bad Request`, while well-formed requests that violate domain rules in `Validate` produce `422 Unprocessable Entity`.
