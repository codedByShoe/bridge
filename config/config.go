package config

import (
	"encoding"
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// LookupFunc retrieves an environment variable by key.
type LookupFunc func(key string) (string, bool)

// Validatable can be implemented by a configuration struct (or pointer to struct)
// to verify cross-field constraints after environment variables are parsed.
type Validatable interface {
	Validate() error
}

// Options configures environment and .env loading behavior in Load and MustLoad.
type Options struct {
	// EnvFiles lists .env files loaded in order when present (later files override
	// earlier .env files, while real environment variables always take highest priority).
	// Defaults to []string{".env"} unless DisableDotEnv is true.
	EnvFiles []string

	// DisableDotEnv skips reading .env files and reads strictly from Lookup / OS env.
	DisableDotEnv bool

	// RequireEnvFiles returns an error if any path in EnvFiles does not exist.
	RequireEnvFiles bool

	// Prefix prepends a global prefix (for example, "APP_") to all env keys.
	Prefix string

	// Lookup overrides os.LookupEnv (ideal for parallel unit tests via MapLookup).
	Lookup LookupFunc
}

// FieldError describes a single missing or invalid configuration variable.
type FieldError struct {
	Key     string
	Field   string
	Message string
}

// Error aggregates all configuration field failures encountered during Load.
type Error struct {
	Errors []FieldError
}

// Error formats all aggregated configuration issues into a readable diagnostic string.
func (e *Error) Error() string {
	if e == nil || len(e.Errors) == 0 {
		return "config: invalid configuration"
	}
	parts := make([]string, 0, len(e.Errors))
	for _, fe := range e.Errors {
		if fe.Key != "" {
			parts = append(parts, fmt.Sprintf("%s (%s): %s", fe.Key, fe.Field, fe.Message))
		} else {
			parts = append(parts, fmt.Sprintf("%s: %s", fe.Field, fe.Message))
		}
	}
	return "config: " + strings.Join(parts, "; ")
}

// Load populates a new configuration struct T from environment variables and
// optional .env files, aggregating any missing required variables or parse failures.
func Load[T any](opts ...Options) (T, error) {
	var zero T
	if len(opts) > 1 {
		return zero, errors.New("config.Load: expected at most one Options struct")
	}

	var opt Options
	if len(opts) == 1 {
		opt = opts[0]
	}

	t := reflect.TypeFor[T]()
	if t.Kind() != reflect.Struct {
		return zero, fmt.Errorf("config.Load: target type must be a struct, got %s", t)
	}

	lookup, err := buildLookup(opt)
	if err != nil {
		return zero, err
	}

	var out T
	outVal := reflect.ValueOf(&out).Elem()
	var fieldErrs []FieldError

	walkConfigStruct(outVal, opt.Prefix, "", lookup, &fieldErrs)
	if len(fieldErrs) > 0 {
		return zero, &Error{Errors: fieldErrs}
	}

	if v, ok := any(&out).(Validatable); ok {
		if err := v.Validate(); err != nil {
			return zero, err
		}
	}

	return out, nil
}

// MustLoad calls Load and panics if loading or validation returns an error.
func MustLoad[T any](opts ...Options) T {
	cfg, err := Load[T](opts...)
	if err != nil {
		panic(err)
	}
	return cfg
}

// MapLookup returns a LookupFunc backed by an in-memory map for isolated,
// t.Parallel()-safe configuration tests.
func MapLookup(values map[string]string) LookupFunc {
	return func(key string) (string, bool) {
		if values == nil {
			return "", false
		}
		v, ok := values[key]
		return v, ok
	}
}

var (
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	durationType        = reflect.TypeFor[time.Duration]()
	urlPtrType          = reflect.TypeFor[*url.URL]()
	urlValType          = reflect.TypeFor[url.URL]()
)

func buildLookup(opt Options) (LookupFunc, error) {
	base := opt.Lookup
	if base == nil {
		base = os.LookupEnv
	}

	if opt.DisableDotEnv {
		return base, nil
	}

	files := opt.EnvFiles
	if len(files) == 0 {
		files = []string{".env"}
	}

	dotValues, err := loadDotEnvFiles(files, opt.RequireEnvFiles)
	if err != nil {
		return nil, err
	}
	if len(dotValues) == 0 {
		return base, nil
	}

	return func(key string) (string, bool) {
		if val, ok := base(key); ok {
			return val, true
		}
		val, ok := dotValues[key]
		return val, ok
	}, nil
}

func walkConfigStruct(
	v reflect.Value,
	envPrefix string,
	fieldPrefix string,
	lookup LookupFunc,
	errs *[]FieldError,
) {
	t := v.Type()
	for f := range t.Fields() {
		if !f.IsExported() {
			if f.Anonymous && f.Type.Kind() == reflect.Struct && !isScalarStructType(f.Type) {
				walkConfigStruct(v.FieldByIndex(f.Index), envPrefix+f.Tag.Get("prefix"), fieldPrefix, lookup, errs)
			}
			continue
		}

		fieldVal := v.FieldByIndex(f.Index)
		fieldPath := f.Name
		if fieldPrefix != "" && !f.Anonymous {
			fieldPath = fieldPrefix + "." + f.Name
		} else if fieldPrefix != "" && f.Anonymous {
			fieldPath = fieldPrefix
		}

		envTag, hasEnv := f.Tag.Lookup("env")
		subPrefix := f.Tag.Get("prefix")

		if !hasEnv && f.Type.Kind() == reflect.Struct && !isScalarStructType(f.Type) {
			nextFieldPrefix := fieldPath
			if f.Anonymous {
				nextFieldPrefix = fieldPrefix
			}
			walkConfigStruct(fieldVal, envPrefix+subPrefix, nextFieldPrefix, lookup, errs)
			continue
		}

		if !hasEnv {
			continue
		}

		envName := strings.TrimSpace(envTag)
		if envName == "" || envName == "-" {
			continue
		}
		fullKey := envPrefix + envName

		required, ok := parseRequired(f, fullKey, fieldPath, errs)
		if !ok {
			continue
		}
		defRaw, hasDefault := f.Tag.Lookup("default")
		if required && hasDefault {
			*errs = append(*errs, FieldError{
				Key:     fullKey,
				Field:   fieldPath,
				Message: `cannot combine required:"true" with a default tag`,
			})
			continue
		}

		raw, present := lookup(fullKey)
		if !present || (raw == "" && (required || hasDefault)) {
			if hasDefault {
				if err := setFieldValue(fieldVal, defRaw); err != nil {
					*errs = append(*errs, FieldError{
						Key:     fullKey,
						Field:   fieldPath,
						Message: fmt.Sprintf("invalid default %q: %v", defRaw, err),
					})
				}
				continue
			}
			if required {
				*errs = append(*errs, FieldError{
					Key:     fullKey,
					Field:   fieldPath,
					Message: "required environment variable is not set",
				})
			}
			continue
		}

		if err := setFieldValue(fieldVal, raw); err != nil {
			*errs = append(*errs, FieldError{
				Key:     fullKey,
				Field:   fieldPath,
				Message: err.Error(),
			})
		}
	}
}

func parseRequired(f reflect.StructField, key, fieldPath string, errs *[]FieldError) (bool, bool) {
	raw, ok := f.Tag.Lookup("required")
	if !ok || raw == "" {
		return false, true
	}
	switch raw {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		*errs = append(*errs, FieldError{
			Key:     key,
			Field:   fieldPath,
			Message: fmt.Sprintf("invalid required tag %q (expected \"true\" or \"false\")", raw),
		})
		return false, false
	}
}

func isScalarStructType(t reflect.Type) bool {
	return t == urlValType ||
		t.Implements(textUnmarshalerType) ||
		reflect.PointerTo(t).Implements(textUnmarshalerType)
}

func setFieldValue(dst reflect.Value, raw string) error {
	t := dst.Type()

	// Check *url.URL and url.URL before generic pointer/struct handling.
	if t == urlPtrType {
		parsed, err := parseHTTPOrGenericURL(raw)
		if err != nil {
			return err
		}
		dst.Set(reflect.ValueOf(parsed))
		return nil
	}
	if t == urlValType {
		parsed, err := parseHTTPOrGenericURL(raw)
		if err != nil {
			return err
		}
		dst.Set(reflect.ValueOf(*parsed))
		return nil
	}

	if t.Kind() == reflect.Slice && t.Elem().Kind() != reflect.Uint8 {
		if strings.TrimSpace(raw) == "" {
			dst.Set(reflect.MakeSlice(t, 0, 0))
			return nil
		}
		parts := strings.Split(raw, ",")
		sliceVal := reflect.MakeSlice(t, len(parts), len(parts))
		for i, p := range parts {
			if err := setScalarValue(sliceVal.Index(i), strings.TrimSpace(p)); err != nil {
				return fmt.Errorf("element [%d]: %w", i, err)
			}
		}
		dst.Set(sliceVal)
		return nil
	}

	if t.Kind() == reflect.Pointer {
		ptr := reflect.New(t.Elem())
		if err := setScalarValue(ptr.Elem(), raw); err != nil {
			return err
		}
		dst.Set(ptr)
		return nil
	}

	return setScalarValue(dst, raw)
}

func setScalarValue(dst reflect.Value, raw string) error {
	t := dst.Type()

	if t == durationType {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return errors.New("must be a valid duration (e.g. \"10s\", \"500ms\")")
		}
		dst.SetInt(int64(d))
		return nil
	}

	if reflect.PointerTo(t).Implements(textUnmarshalerType) {
		u, _ := reflect.TypeAssert[encoding.TextUnmarshaler](dst.Addr())
		if err := u.UnmarshalText([]byte(raw)); err != nil {
			return fmt.Errorf("invalid value: %w", err)
		}
		return nil
	}

	switch t.Kind() {
	case reflect.String:
		dst.SetString(raw)
		return nil
	case reflect.Bool:
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return errors.New("must be a boolean (true or false)")
		}
		dst.SetBool(v)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v, err := strconv.ParseInt(raw, 10, t.Bits())
		if err != nil {
			return errors.New("must be a valid integer")
		}
		dst.SetInt(v)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v, err := strconv.ParseUint(raw, 10, t.Bits())
		if err != nil {
			return errors.New("must be a valid non-negative integer")
		}
		dst.SetUint(v)
		return nil
	case reflect.Float32, reflect.Float64:
		v, err := strconv.ParseFloat(raw, t.Bits())
		if err != nil {
			return errors.New("must be a valid number")
		}
		dst.SetFloat(v)
		return nil
	default:
		return fmt.Errorf("unsupported configuration field type %s", t)
	}
}

func parseHTTPOrGenericURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" {
		return nil, errors.New("must be a valid URL with scheme")
	}
	return u, nil
}
