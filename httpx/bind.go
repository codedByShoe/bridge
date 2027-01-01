package httpx

import (
	"bytes"
	"encoding"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ParamLocation identifies the HTTP request source for a bound struct field.
type ParamLocation string

const (
	ParamPath   ParamLocation = "path"
	ParamQuery  ParamLocation = "query"
	ParamHeader ParamLocation = "header"
	ParamCookie ParamLocation = "cookie"
)

// ParamInfo describes a single bound parameter on an Input struct for route
// introspection and downstream code generation (such as tsgen).
type ParamInfo struct {
	Name       string
	FieldName  string
	Location   ParamLocation
	Type       reflect.Type
	Required   bool
	HasDefault bool
	Default    string
}

var (
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	validatableType     = reflect.TypeFor[Validatable]()
	httpCookiePtrType   = reflect.TypeFor[*http.Cookie]()
	durationType        = reflect.TypeFor[time.Duration]()
	byteSliceType       = reflect.TypeFor[[]byte]()
)

type scalarParser func(raw string, dst reflect.Value) error

type paramBinder struct {
	info        ParamInfo
	fieldIndex  []int
	locationKey string // e.g. "query.page"
	isSlice     bool
	isPtr       bool
	isCookiePtr bool
	elemType    reflect.Type
	parseElem   scalarParser
	defaultVal  reflect.Value
}

type inputPlan[In any] struct {
	inputType            reflect.Type
	params               []ParamInfo
	paramBinders         []paramBinder
	needsQuery           bool
	hasBody              bool
	bodyIndex            []int
	bodyType             reflect.Type
	bodyOptional         bool
	hasRawBody           bool
	rawBodyIndex         []int
	rawBodyRequired      bool
	inputValidatable     bool
	embeddedValidatables [][]int
	bodyValidatable      bool
	isEmpty              bool
}

func compileInputPlan[In any](method, fullPattern string) *inputPlan[In] {
	t := reflect.TypeFor[In]()
	prefix := fmt.Sprintf("httpx: %s %s", method, fullPattern)
	if t.Kind() != reflect.Struct {
		panic(fmt.Sprintf("%s: input type must be a struct, got %s (pass the struct value type; Handler already receives *In)", prefix, t))
	}

	wildcards := extractPathWildcards(fullPattern)
	plan := &inputPlan[In]{
		inputType:        t,
		inputValidatable: reflect.PointerTo(t).Implements(validatableType),
	}

	walkInputStruct(t, nil, prefix, wildcards, plan)

	plan.isEmpty = len(plan.paramBinders) == 0 &&
		!plan.hasBody &&
		!plan.hasRawBody &&
		!plan.inputValidatable &&
		len(plan.embeddedValidatables) == 0 &&
		!plan.bodyValidatable

	return plan
}

func walkInputStruct[In any](
	t reflect.Type,
	indexPrefix []int,
	errPrefix string,
	wildcards map[string]bool,
	plan *inputPlan[In],
) {
	for f := range t.Fields() {
		if !f.IsExported() {
			if f.Anonymous && f.Tag == "" && f.Type.Kind() == reflect.Struct && !implementsTextUnmarshaler(f.Type) {
				idx := append(slices.Clone(indexPrefix), f.Index...)
				walkInputStruct(f.Type, idx, errPrefix, wildcards, plan)
			}
			continue
		}
		idx := append(slices.Clone(indexPrefix), f.Index...)

		if f.Anonymous && f.Tag == "" && f.Type.Kind() == reflect.Struct && !implementsTextUnmarshaler(f.Type) {
			if reflect.PointerTo(f.Type).Implements(validatableType) {
				plan.embeddedValidatables = append(plan.embeddedValidatables, idx)
			}
			walkInputStruct(f.Type, idx, errPrefix, wildcards, plan)
			continue
		}

		loc, wireName := extractParamTag(f, errPrefix)

		if f.Name == "Body" && loc == "" {
			if plan.hasBody || plan.hasRawBody {
				panic(fmt.Sprintf("%s: input struct cannot declare multiple Body/RawBody fields", errPrefix))
			}
			reqFlag := parseRequiredTag(f, errPrefix)
			plan.hasBody = true
			plan.bodyIndex = idx
			plan.bodyType = f.Type
			plan.bodyOptional = f.Type.Kind() == reflect.Pointer && !reqFlag
			bodyBase := f.Type
			if bodyBase.Kind() == reflect.Pointer {
				bodyBase = bodyBase.Elem()
			}
			plan.bodyValidatable = reflect.PointerTo(bodyBase).Implements(validatableType)
			continue
		}

		if f.Name == "RawBody" && loc == "" {
			if plan.hasBody || plan.hasRawBody {
				panic(fmt.Sprintf("%s: input struct cannot declare multiple Body/RawBody fields", errPrefix))
			}
			if f.Type != byteSliceType {
				panic(fmt.Sprintf("%s: RawBody field must have type []byte, got %s", errPrefix, f.Type))
			}
			plan.hasRawBody = true
			plan.rawBodyIndex = idx
			plan.rawBodyRequired = parseRequiredTag(f, errPrefix)
			continue
		}

		if loc == "" {
			continue
		}

		if f.Name == "Body" || f.Name == "RawBody" {
			panic(fmt.Sprintf("%s: special field %s cannot also carry a %s tag", errPrefix, f.Name, loc))
		}

		binder := compileParamBinder(f, idx, loc, wireName, errPrefix, wildcards)
		if loc == ParamQuery {
			plan.needsQuery = true
		}
		plan.params = append(plan.params, binder.info)
		plan.paramBinders = append(plan.paramBinders, binder)
	}
}

func extractParamTag(f reflect.StructField, errPrefix string) (ParamLocation, string) {
	var foundLoc ParamLocation
	var foundName string
	count := 0

	for _, candidate := range []ParamLocation{ParamPath, ParamQuery, ParamHeader, ParamCookie} {
		val, ok := f.Tag.Lookup(string(candidate))
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		if val == "" || val == "-" {
			panic(fmt.Sprintf("%s: field %s has empty %s tag", errPrefix, f.Name, candidate))
		}
		count++
		foundLoc = candidate
		foundName = val
	}

	if count > 1 {
		panic(fmt.Sprintf("%s: field %s cannot specify multiple parameter source tags", errPrefix, f.Name))
	}
	return foundLoc, foundName
}

func parseRequiredTag(f reflect.StructField, errPrefix string) bool {
	raw, ok := f.Tag.Lookup("required")
	if !ok || raw == "" {
		return false
	}
	switch raw {
	case "true":
		return true
	case "false":
		return false
	default:
		panic(fmt.Sprintf("%s: field %s has invalid required tag %q (expected \"true\" or \"false\")", errPrefix, f.Name, raw))
	}
}

func compileParamBinder(
	f reflect.StructField,
	idx []int,
	loc ParamLocation,
	wireName string,
	errPrefix string,
	wildcards map[string]bool,
) paramBinder {
	reqFlag := parseRequiredTag(f, errPrefix)
	defRaw, hasDefault := f.Tag.Lookup("default")

	if loc == ParamPath {
		if !wildcards[wireName] {
			panic(fmt.Sprintf("%s: field %s has tag path:%q, which does not match any {wildcard} in pattern", errPrefix, f.Name, wireName))
		}
		if hasDefault {
			panic(fmt.Sprintf("%s: path field %s cannot have a default tag", errPrefix, f.Name))
		}
		reqFlag = true
	} else if reqFlag && hasDefault {
		panic(fmt.Sprintf("%s: field %s cannot combine required:\"true\" with a default tag", errPrefix, f.Name))
	}

	b := paramBinder{
		info: ParamInfo{
			Name:       wireName,
			FieldName:  f.Name,
			Location:   loc,
			Type:       f.Type,
			Required:   reqFlag,
			HasDefault: hasDefault,
			Default:    defRaw,
		},
		fieldIndex:  idx,
		locationKey: string(loc) + "." + wireName,
	}

	ft := f.Type

	if loc == ParamCookie && ft == httpCookiePtrType {
		if hasDefault {
			panic(fmt.Sprintf("%s: *http.Cookie field %s cannot have a default tag", errPrefix, f.Name))
		}
		b.isCookiePtr = true
		return b
	}

	if ft.Kind() == reflect.Slice && ft != byteSliceType {
		if loc == ParamPath || loc == ParamCookie {
			panic(fmt.Sprintf("%s: %s field %s cannot bind to slice type %s", errPrefix, loc, f.Name, ft))
		}
		b.isSlice = true
		b.elemType = ft.Elem()
		if b.elemType.Kind() == reflect.Pointer {
			panic(fmt.Sprintf("%s: field %s slice of pointers (%s) is not supported", errPrefix, f.Name, ft))
		}
		b.parseElem = compileScalarParser(b.elemType, f.Name, errPrefix)

		if hasDefault {
			if defRaw == "" {
				b.defaultVal = reflect.MakeSlice(ft, 0, 0)
			} else {
				parts := strings.Split(defRaw, ",")
				defSlice := reflect.MakeSlice(ft, len(parts), len(parts))
				for i, p := range parts {
					if err := b.parseElem(strings.TrimSpace(p), defSlice.Index(i)); err != nil {
						panic(fmt.Sprintf("%s: field %s has invalid default %q: %v", errPrefix, f.Name, defRaw, err))
					}
				}
				b.defaultVal = defSlice
			}
		}
		return b
	}

	if ft.Kind() == reflect.Pointer {
		if loc == ParamPath {
			panic(fmt.Sprintf("%s: path field %s cannot be a pointer type (%s); path parameters are always present", errPrefix, f.Name, ft))
		}
		b.isPtr = true
		b.elemType = ft.Elem()
		if b.elemType.Kind() == reflect.Pointer || b.elemType.Kind() == reflect.Slice {
			panic(fmt.Sprintf("%s: field %s has unsupported pointer target %s", errPrefix, f.Name, ft))
		}
		b.parseElem = compileScalarParser(b.elemType, f.Name, errPrefix)

		if hasDefault {
			ptr := reflect.New(b.elemType)
			if err := b.parseElem(defRaw, ptr.Elem()); err != nil {
				panic(fmt.Sprintf("%s: field %s has invalid default %q: %v", errPrefix, f.Name, defRaw, err))
			}
			b.defaultVal = ptr.Elem()
		}
		return b
	}

	b.elemType = ft
	b.parseElem = compileScalarParser(ft, f.Name, errPrefix)
	if hasDefault {
		val := reflect.New(ft).Elem()
		if err := b.parseElem(defRaw, val); err != nil {
			panic(fmt.Sprintf("%s: field %s has invalid default %q: %v", errPrefix, f.Name, defRaw, err))
		}
		b.defaultVal = val
	}
	return b
}

func implementsTextUnmarshaler(t reflect.Type) bool {
	return t.Implements(textUnmarshalerType) || reflect.PointerTo(t).Implements(textUnmarshalerType)
}

func compileScalarParser(t reflect.Type, fieldName, errPrefix string) scalarParser {
	if t == durationType {
		return func(raw string, dst reflect.Value) error {
			d, err := time.ParseDuration(raw)
			if err != nil {
				return fmt.Errorf("must be a valid duration (e.g. \"5s\", \"100ms\")")
			}
			dst.SetInt(int64(d))
			return nil
		}
	}

	if reflect.PointerTo(t).Implements(textUnmarshalerType) {
		return func(raw string, dst reflect.Value) error {
			u, _ := reflect.TypeAssert[encoding.TextUnmarshaler](dst.Addr())
			if err := u.UnmarshalText([]byte(raw)); err != nil {
				return fmt.Errorf("invalid value: %w", err)
			}
			return nil
		}
	}

	switch t.Kind() {
	case reflect.String:
		return func(raw string, dst reflect.Value) error {
			dst.SetString(raw)
			return nil
		}
	case reflect.Bool:
		return func(raw string, dst reflect.Value) error {
			v, err := strconv.ParseBool(raw)
			if err != nil {
				return errors.New("must be a boolean (true or false)")
			}
			dst.SetBool(v)
			return nil
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		bits := t.Bits()
		return func(raw string, dst reflect.Value) error {
			v, err := strconv.ParseInt(raw, 10, bits)
			if err != nil {
				return errors.New("must be a valid integer")
			}
			dst.SetInt(v)
			return nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		bits := t.Bits()
		return func(raw string, dst reflect.Value) error {
			v, err := strconv.ParseUint(raw, 10, bits)
			if err != nil {
				return errors.New("must be a valid non-negative integer")
			}
			dst.SetUint(v)
			return nil
		}
	case reflect.Float32, reflect.Float64:
		bits := t.Bits()
		return func(raw string, dst reflect.Value) error {
			v, err := strconv.ParseFloat(raw, bits)
			if err != nil {
				return errors.New("must be a valid number")
			}
			dst.SetFloat(v)
			return nil
		}
	default:
		panic(fmt.Sprintf("%s: field %s has unsupported parameter type %s", errPrefix, fieldName, t))
	}
}

func (p *inputPlan[In]) bindAndValidate(
	w http.ResponseWriter,
	req *http.Request,
	maxBodyBytes int64,
	jsonOpts json.Options,
) (*In, *Error) {
	in := new(In)
	if p.isEmpty {
		return in, nil
	}

	inVal := reflect.ValueOf(in).Elem()
	var fieldErrs []FieldError

	var queryVals url.Values
	if p.needsQuery && req.URL != nil {
		queryVals = req.URL.Query()
	}

	for i := range p.paramBinders {
		b := &p.paramBinders[i]
		dst := inVal.FieldByIndex(b.fieldIndex)
		b.bindField(req, queryVals, dst, &fieldErrs)
	}

	if p.hasBody {
		if httpErr := p.bindJSONBody(w, req, inVal, maxBodyBytes, jsonOpts, &fieldErrs); httpErr != nil {
			return nil, httpErr
		}
	} else if p.hasRawBody {
		if httpErr := p.bindRawBody(w, req, inVal, maxBodyBytes, &fieldErrs); httpErr != nil {
			return nil, httpErr
		}
	}

	if len(fieldErrs) > 0 {
		return nil, BadRequest("invalid request").WithErrors(fieldErrs...)
	}

	if p.inputValidatable || len(p.embeddedValidatables) > 0 || p.bodyValidatable {
		v := NewValidator()
		if p.inputValidatable {
			any(in).(Validatable).Validate(v)
		} else {
			for _, idx := range p.embeddedValidatables {
				addr := inVal.FieldByIndex(idx).Addr()
				if addr.CanInterface() {
					if val, ok := reflect.TypeAssert[Validatable](addr); ok {
						val.Validate(v)
					}
				}
			}
		}
		if p.bodyValidatable {
			bodyField := inVal.FieldByIndex(p.bodyIndex)
			if p.bodyType.Kind() == reflect.Pointer {
				if !bodyField.IsNil() {
					if val, ok := reflect.TypeAssert[Validatable](bodyField); ok {
						val.Validate(v)
					}
				}
			} else if val, ok := reflect.TypeAssert[Validatable](bodyField.Addr()); ok {
				val.Validate(v)
			}
		}
		if v.HasErrors() {
			return nil, UnprocessableEntity("validation failed", v.Errors()...)
		}
	}

	return in, nil
}

func (b *paramBinder) bindField(
	req *http.Request,
	queryVals url.Values,
	dst reflect.Value,
	fieldErrs *[]FieldError,
) {
	if b.isCookiePtr {
		c, err := req.Cookie(b.info.Name)
		if err != nil {
			if b.info.Required {
				*fieldErrs = append(*fieldErrs, FieldError{
					Location: b.locationKey,
					Message:  "is required",
				})
			}
			return
		}
		dst.Set(reflect.ValueOf(c))
		return
	}

	if b.isSlice {
		var vals []string
		switch b.info.Location {
		case ParamQuery:
			vals = queryVals[b.info.Name]
		case ParamHeader:
			vals = req.Header.Values(b.info.Name)
		}

		if len(vals) == 0 {
			if b.info.HasDefault {
				cloned := reflect.MakeSlice(dst.Type(), b.defaultVal.Len(), b.defaultVal.Len())
				reflect.Copy(cloned, b.defaultVal)
				dst.Set(cloned)
				return
			}
			if b.info.Required {
				*fieldErrs = append(*fieldErrs, FieldError{
					Location: b.locationKey,
					Message:  "is required",
				})
			}
			return
		}

		sliceVal := reflect.MakeSlice(dst.Type(), len(vals), len(vals))
		hasElemErr := false
		for i, raw := range vals {
			if err := b.parseElem(raw, sliceVal.Index(i)); err != nil {
				hasElemErr = true
				*fieldErrs = append(*fieldErrs, FieldError{
					Location: fmt.Sprintf("%s[%d]", b.locationKey, i),
					Message:  err.Error(),
				})
			}
		}
		if !hasElemErr {
			dst.Set(sliceVal)
		}
		return
	}

	raw, present := extractSingleParam(req, queryVals, b.info.Location, b.info.Name)
	if !present || (raw == "" && b.info.Location != ParamPath && (b.info.Required || b.info.HasDefault)) {
		if b.info.HasDefault {
			if b.isPtr {
				ptr := reflect.New(b.elemType)
				ptr.Elem().Set(b.defaultVal)
				dst.Set(ptr)
			} else {
				dst.Set(b.defaultVal)
			}
			return
		}
		if b.info.Required {
			*fieldErrs = append(*fieldErrs, FieldError{
				Location: b.locationKey,
				Message:  "is required",
			})
		}
		return
	}

	if b.isPtr {
		ptr := reflect.New(b.elemType)
		if err := b.parseElem(raw, ptr.Elem()); err != nil {
			*fieldErrs = append(*fieldErrs, FieldError{
				Location: b.locationKey,
				Message:  err.Error(),
			})
			return
		}
		dst.Set(ptr)
		return
	}

	if err := b.parseElem(raw, dst); err != nil {
		*fieldErrs = append(*fieldErrs, FieldError{
			Location: b.locationKey,
			Message:  err.Error(),
		})
	}
}

func extractSingleParam(req *http.Request, queryVals url.Values, loc ParamLocation, name string) (string, bool) {
	switch loc {
	case ParamPath:
		val := req.PathValue(name)
		return val, val != ""
	case ParamQuery:
		vals, ok := queryVals[name]
		if !ok || len(vals) == 0 {
			return "", false
		}
		return vals[0], true
	case ParamHeader:
		vals := req.Header.Values(name)
		if len(vals) == 0 {
			return "", false
		}
		return vals[0], true
	case ParamCookie:
		c, err := req.Cookie(name)
		if err != nil {
			return "", false
		}
		return c.Value, true
	default:
		return "", false
	}
}

func (p *inputPlan[In]) bindJSONBody(
	w http.ResponseWriter,
	req *http.Request,
	inVal reflect.Value,
	maxBodyBytes int64,
	jsonOpts json.Options,
	fieldErrs *[]FieldError,
) *Error {
	data, httpErr := readBoundedBody(w, req, maxBodyBytes)
	if httpErr != nil {
		return httpErr
	}

	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		if !p.bodyOptional {
			*fieldErrs = append(*fieldErrs, FieldError{
				Location: "body",
				Message:  "request body is required",
			})
		}
		return nil
	}

	if ct := strings.TrimSpace(req.Header.Get("Content-Type")); ct != "" {
		mediaType, _, err := mime.ParseMediaType(ct)
		if err != nil || (!strings.EqualFold(mediaType, "application/json") && !strings.HasSuffix(strings.ToLower(mediaType), "+json")) {
			return UnsupportedMediaType("Content-Type must be application/json")
		}
	}

	bodyField := inVal.FieldByIndex(p.bodyIndex)
	if err := json.Unmarshal(trimmed, bodyField.Addr().Interface(), jsonOpts); err != nil {
		*fieldErrs = append(*fieldErrs, formatJSONUnmarshalError(err))
	}
	return nil
}

func (p *inputPlan[In]) bindRawBody(
	w http.ResponseWriter,
	req *http.Request,
	inVal reflect.Value,
	maxBodyBytes int64,
	fieldErrs *[]FieldError,
) *Error {
	data, httpErr := readBoundedBody(w, req, maxBodyBytes)
	if httpErr != nil {
		return httpErr
	}
	if len(data) == 0 && p.rawBodyRequired {
		*fieldErrs = append(*fieldErrs, FieldError{
			Location: "body",
			Message:  "request body is required",
		})
		return nil
	}
	inVal.FieldByIndex(p.rawBodyIndex).SetBytes(data)
	return nil
}

func readBoundedBody(w http.ResponseWriter, req *http.Request, maxBodyBytes int64) ([]byte, *Error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, nil
	}
	reader := req.Body
	if maxBodyBytes > 0 {
		reader = http.MaxBytesReader(w, req.Body, maxBodyBytes)
	}
	defer func() { _ = reader.Close() }()

	data, err := io.ReadAll(reader)
	if err != nil {
		if maxErr, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, ContentTooLarge(fmt.Sprintf("request body exceeds maximum size of %d bytes", maxErr.Limit))
		}
		return nil, BadRequest("failed to read request body").WithCause(err)
	}
	return data, nil
}

func formatJSONUnmarshalError(err error) FieldError {
	if semErr, ok := errors.AsType[*json.SemanticError](err); ok {
		loc := jsonPointerToLocation(string(semErr.JSONPointer))
		msg := strings.TrimPrefix(semErr.Error(), "json: ")
		return FieldError{
			Location: loc,
			Message:  msg,
		}
	}

	if synErr, ok := errors.AsType[*jsontext.SyntacticError](err); ok {
		msg := strings.TrimPrefix(synErr.Error(), "jsontext: ")
		return FieldError{
			Location: "body",
			Message:  "malformed JSON: " + msg,
		}
	}

	return FieldError{
		Location: "body",
		Message:  strings.TrimPrefix(err.Error(), "json: "),
	}
}

func jsonPointerToLocation(ptr string) string {
	if ptr == "" || ptr == "/" {
		return "body"
	}
	trimmed := strings.TrimPrefix(ptr, "/")
	parts := strings.Split(trimmed, "/")
	for i, p := range parts {
		p = strings.ReplaceAll(p, "~1", "/")
		p = strings.ReplaceAll(p, "~0", "~")
		parts[i] = p
	}
	return "body." + strings.Join(parts, ".")
}

func extractPathWildcards(pattern string) map[string]bool {
	out := make(map[string]bool)
	rest := pattern
	for {
		start := strings.IndexByte(rest, '{')
		if start < 0 {
			break
		}
		end := strings.IndexByte(rest[start:], '}')
		if end < 0 {
			break
		}
		name := rest[start+1 : start+end]
		rest = rest[start+end+1:]
		if name == "$" || name == "" {
			continue
		}
		name = strings.TrimSuffix(name, "...")
		if name != "" {
			out[name] = true
		}
	}
	return out
}
