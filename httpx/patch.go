package httpx

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

// Patch represents a tri-state JSON field for partial-update (PATCH) payloads:
//   - Omitted: Set == false (field was absent from the JSON object)
//   - Null:    Set == true && Null == true (field was explicitly JSON null)
//   - Value:   Set == true && Null == false (field carried a decoded value T)
type Patch[T any] struct {
	Set   bool
	Null  bool
	Value T
}

// PatchValue constructs a Patch[T] carrying a concrete non-null value.
func PatchValue[T any](v T) Patch[T] {
	return Patch[T]{
		Set:   true,
		Value: v,
	}
}

// PatchNull constructs a Patch[T] representing an explicit JSON null.
func PatchNull[T any]() Patch[T] {
	return Patch[T]{
		Set:  true,
		Null: true,
	}
}

// IsZero reports whether the field was omitted (!p.Set), enabling
// encoding/json/v2 `json:"field,omitzero"` omission when marshaling.
func (p Patch[T]) IsZero() bool {
	return !p.Set
}

// HasValue reports whether a concrete non-null value was provided (p.Set && !p.Null).
func (p Patch[T]) HasValue() bool {
	return p.Set && !p.Null
}

// Ptr returns a pointer to a copy of p.Value when p.HasValue() is true, or nil otherwise.
func (p Patch[T]) Ptr() *T {
	if !p.HasValue() {
		return nil
	}
	v := p.Value
	return &v
}

// Apply merges p onto an existing nullable value:
//   - Omitted (!p.Set): returns current unchanged
//   - Null (p.Null):    returns nil
//   - Value:            returns a pointer to a copy of p.Value
func (p Patch[T]) Apply(current *T) *T {
	if !p.Set {
		return current
	}
	if p.Null {
		return nil
	}
	v := p.Value
	return &v
}

// MarshalJSONTo encodes JSON null when !p.Set || p.Null, or p.Value otherwise.
func (p Patch[T]) MarshalJSONTo(enc *jsontext.Encoder) error {
	if !p.Set || p.Null {
		return enc.WriteToken(jsontext.Null)
	}
	return json.MarshalEncode(enc, p.Value)
}

// UnmarshalJSONFrom decodes JSON null or T from an encoding/json/v2 jsontext.Decoder,
// preserving exact JSONPointer field error locations on type mismatches.
func (p *Patch[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == 'n' {
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		var zero T
		p.Set = true
		p.Null = true
		p.Value = zero
		return nil
	}
	var val T
	if err := json.UnmarshalDecode(dec, &val); err != nil {
		return err
	}
	p.Set = true
	p.Null = false
	p.Value = val
	return nil
}
