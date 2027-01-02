package httpx

import (
	"fmt"
	"slices"
)

// Validatable can be implemented by an Input struct and/or its Body struct
// to perform explicit, compiler-checked request validation.
type Validatable interface {
	Validate(v *Validator)
}

// Validator collects field-level validation errors during request validation.
type Validator struct {
	errors              []FieldError
	paginationValidated bool
}

// NewValidator creates an empty Validator.
func NewValidator() *Validator {
	return &Validator{}
}

// Check records a field error at location if ok is false.
func (v *Validator) Check(ok bool, location, message string) {
	if !ok {
		v.AddError(location, message)
	}
}

// Checkf records a formatted field error at location if ok is false.
func (v *Validator) Checkf(ok bool, location, format string, args ...any) {
	if !ok {
		v.AddError(location, fmt.Sprintf(format, args...))
	}
}

// AddError appends a field error at location unless an identical
// (location, message) pair has already been recorded on v.
func (v *Validator) AddError(location, message string) {
	fe := FieldError{
		Location: location,
		Message:  message,
	}
	if slices.Contains(v.errors, fe) {
		return
	}
	v.errors = append(v.errors, fe)
}

// HasErrors reports whether at least one validation error has been recorded.
func (v *Validator) HasErrors() bool {
	return len(v.errors) > 0
}

// Errors returns a copy of all recorded validation errors.
func (v *Validator) Errors() []FieldError {
	return slices.Clone(v.errors)
}
