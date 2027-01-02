package httpx

import (
	"encoding"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	ioReaderType      = reflect.TypeFor[io.Reader]()
	timeType          = reflect.TypeFor[time.Time]()
	cookieSliceType   = reflect.TypeFor[[]*http.Cookie]()
	stringSliceType   = reflect.TypeFor[[]string]()
	streamFuncType    = reflect.TypeFor[func(http.ResponseWriter) error]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
	fmtStringerType   = reflect.TypeFor[fmt.Stringer]()
)

type outputBodyKind uint8

const (
	bodyNone outputBodyKind = iota
	bodyJSON
	bodyBytes
	bodyString
	bodyReader
	bodyStream
)

type headerWriter func(h http.Header, field reflect.Value)
type cookieWriter func(w http.ResponseWriter, field reflect.Value)

type headerBinding struct {
	index []int
	write headerWriter
}

type cookieBinding struct {
	index []int
	write cookieWriter
}

type outputPlan[Out any] struct {
	outputType       reflect.Type
	responseBodyType reflect.Type
	defaultStatus    int
	hasStatus        bool
	statusIndex      []int
	headers          []headerBinding
	cookies          []cookieBinding
	bodyKind         outputBodyKind
	bodyIndex        []int
}

func compileOutputPlan[Out any](method, fullPattern string, explicitDefaultStatus int) *outputPlan[Out] {
	t := reflect.TypeFor[Out]()
	prefix := fmt.Sprintf("httpx: %s %s", method, fullPattern)
	if t.Kind() != reflect.Struct {
		panic(fmt.Sprintf("%s: output type must be a struct, got %s (Handler already returns *Out)", prefix, t))
	}

	plan := &outputPlan[Out]{
		outputType: t,
	}

	walkOutputStruct(t, nil, prefix, plan)

	if explicitDefaultStatus != 0 {
		plan.defaultStatus = explicitDefaultStatus
	} else if plan.bodyKind != bodyNone {
		plan.defaultStatus = http.StatusOK
	} else {
		plan.defaultStatus = http.StatusNoContent
	}

	return plan
}

func walkOutputStruct[Out any](
	t reflect.Type,
	indexPrefix []int,
	errPrefix string,
	plan *outputPlan[Out],
) {
	for f := range t.Fields() {
		if !f.IsExported() {
			continue
		}
		idx := append(slices.Clone(indexPrefix), f.Index...)

		if f.Anonymous && f.Tag == "" && f.Type.Kind() == reflect.Struct && f.Type != timeType {
			walkOutputStruct(f.Type, idx, errPrefix, plan)
			continue
		}

		if hdrName, ok := f.Tag.Lookup("header"); ok {
			hdrName = strings.TrimSpace(hdrName)
			if hdrName == "" || hdrName == "-" {
				panic(fmt.Sprintf("%s: output field %s has empty header tag", errPrefix, f.Name))
			}
			if f.Name == "Body" || f.Name == "Stream" || f.Name == "Status" {
				panic(fmt.Sprintf("%s: special output field %s cannot carry a header tag", errPrefix, f.Name))
			}
			plan.headers = append(plan.headers, headerBinding{
				index: idx,
				write: compileHeaderWriter(hdrName, f.Type, f.Name, errPrefix),
			})
			continue
		}

		if f.Type == httpCookiePtrType {
			plan.cookies = append(plan.cookies, cookieBinding{
				index: idx,
				write: func(w http.ResponseWriter, field reflect.Value) {
					if c, ok := reflect.TypeAssert[*http.Cookie](field); ok && c != nil {
						http.SetCookie(w, c)
					}
				},
			})
			continue
		}

		if f.Type == cookieSliceType {
			plan.cookies = append(plan.cookies, cookieBinding{
				index: idx,
				write: func(w http.ResponseWriter, field reflect.Value) {
					cookies, _ := reflect.TypeAssert[[]*http.Cookie](field)
					for _, c := range cookies {
						if c != nil {
							http.SetCookie(w, c)
						}
					}
				},
			})
			continue
		}

		switch f.Name {
		case "Status":
			if f.Type.Kind() != reflect.Int {
				panic(fmt.Sprintf("%s: output Status field must have type int, got %s", errPrefix, f.Type))
			}
			if plan.hasStatus {
				panic(fmt.Sprintf("%s: output struct cannot declare multiple Status fields", errPrefix))
			}
			plan.hasStatus = true
			plan.statusIndex = idx

		case "Body":
			if plan.bodyKind != bodyNone {
				panic(fmt.Sprintf("%s: output struct cannot declare both Body and Stream fields", errPrefix))
			}
			plan.bodyIndex = idx
			plan.responseBodyType = f.Type
			switch {
			case f.Type == byteSliceType:
				plan.bodyKind = bodyBytes
			case f.Type.Kind() == reflect.String:
				plan.bodyKind = bodyString
			case f.Type.Implements(ioReaderType):
				plan.bodyKind = bodyReader
			default:
				plan.bodyKind = bodyJSON
			}

		case "Stream":
			if plan.bodyKind != bodyNone {
				panic(fmt.Sprintf("%s: output struct cannot declare both Body and Stream fields", errPrefix))
			}
			if f.Type != streamFuncType {
				panic(fmt.Sprintf("%s: output Stream field must have type func(http.ResponseWriter) error, got %s", errPrefix, f.Type))
			}
			plan.bodyKind = bodyStream
			plan.bodyIndex = idx
		}
	}
}

func compileHeaderWriter(name string, t reflect.Type, fieldName, errPrefix string) headerWriter {
	if t == stringSliceType {
		return func(h http.Header, field reflect.Value) {
			for i := range field.Len() {
				if s := field.Index(i).String(); s != "" {
					h.Add(name, s)
				}
			}
		}
	}

	if t.Kind() == reflect.Pointer {
		elemWriter := compileScalarHeaderFormatter(t.Elem(), fieldName, errPrefix)
		return func(h http.Header, field reflect.Value) {
			if field.IsNil() {
				return
			}
			if s, ok := elemWriter(field.Elem()); ok {
				h.Set(name, s)
			}
		}
	}

	formatter := compileScalarHeaderFormatter(t, fieldName, errPrefix)
	return func(h http.Header, field reflect.Value) {
		if s, ok := formatter(field); ok {
			h.Set(name, s)
		}
	}
}

func compileScalarHeaderFormatter(t reflect.Type, fieldName, errPrefix string) func(reflect.Value) (string, bool) {
	if t == timeType {
		return func(v reflect.Value) (string, bool) {
			tm, _ := reflect.TypeAssert[time.Time](v)
			if tm.IsZero() {
				return "", false
			}
			return tm.UTC().Format(http.TimeFormat), true
		}
	}

	if t.Implements(textMarshalerType) {
		return func(v reflect.Value) (string, bool) {
			m, ok := reflect.TypeAssert[encoding.TextMarshaler](v)
			if !ok {
				return "", false
			}
			b, err := m.MarshalText()
			if err != nil || len(b) == 0 {
				return "", false
			}
			return string(b), true
		}
	}

	switch t.Kind() {
	case reflect.String:
		return func(v reflect.Value) (string, bool) {
			s := v.String()
			return s, s != ""
		}
	case reflect.Bool:
		return func(v reflect.Value) (string, bool) {
			return strconv.FormatBool(v.Bool()), true
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return func(v reflect.Value) (string, bool) {
			return strconv.FormatInt(v.Int(), 10), true
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return func(v reflect.Value) (string, bool) {
			return strconv.FormatUint(v.Uint(), 10), true
		}
	default:
		if t.Implements(fmtStringerType) {
			return func(v reflect.Value) (string, bool) {
				str, ok := reflect.TypeAssert[fmt.Stringer](v)
				if !ok {
					return "", false
				}
				s := str.String()
				return s, s != ""
			}
		}
		panic(fmt.Sprintf("%s: output field %s has unsupported header type %s", errPrefix, fieldName, t))
	}
}

func (p *outputPlan[Out]) writeResponse(
	w http.ResponseWriter,
	req *http.Request,
	out *Out,
	jsonOpts json.Options,
) error {
	if out == nil {
		status := p.defaultStatus
		if p.bodyKind != bodyNone && status == http.StatusOK {
			status = http.StatusNoContent
		}
		w.WriteHeader(status)
		return nil
	}

	outVal := reflect.ValueOf(out).Elem()
	status := p.defaultStatus
	if p.hasStatus {
		if code := int(outVal.FieldByIndex(p.statusIndex).Int()); code != 0 {
			status = code
		}
	}

	// Buffer JSON first so any marshal failure returns an error before headers or status are sent.
	var jsonBytes []byte
	if p.bodyKind == bodyJSON {
		bodyVal := outVal.FieldByIndex(p.bodyIndex)
		var err error
		jsonBytes, err = json.Marshal(bodyVal.Interface(), jsonOpts)
		if err != nil {
			return fmt.Errorf("httpx: failed to marshal response body: %w", err)
		}
	}

	hdr := w.Header()
	for i := range p.headers {
		hb := &p.headers[i]
		hb.write(hdr, outVal.FieldByIndex(hb.index))
	}
	for i := range p.cookies {
		cb := &p.cookies[i]
		cb.write(w, outVal.FieldByIndex(cb.index))
	}

	skipBody := (req != nil && req.Method == http.MethodHead) ||
		status == http.StatusNoContent ||
		status == http.StatusNotModified

	switch p.bodyKind {
	case bodyNone:
		w.WriteHeader(status)
		return nil

	case bodyJSON:
		if hdr.Get("Content-Type") == "" {
			hdr.Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		if !skipBody {
			_, _ = w.Write(jsonBytes)
		}
		return nil

	case bodyBytes:
		raw := outVal.FieldByIndex(p.bodyIndex).Bytes()
		if hdr.Get("Content-Type") == "" {
			hdr.Set("Content-Type", "application/octet-stream")
		}
		w.WriteHeader(status)
		if !skipBody && len(raw) > 0 {
			_, _ = w.Write(raw)
		}
		return nil

	case bodyString:
		str := outVal.FieldByIndex(p.bodyIndex).String()
		if hdr.Get("Content-Type") == "" {
			hdr.Set("Content-Type", "text/plain; charset=utf-8")
		}
		w.WriteHeader(status)
		if !skipBody && len(str) > 0 {
			_, _ = io.WriteString(w, str)
		}
		return nil

	case bodyReader:
		val := outVal.FieldByIndex(p.bodyIndex)
		if val.IsNil() {
			w.WriteHeader(status)
			return nil
		}
		reader, _ := reflect.TypeAssert[io.Reader](val)
		if closer, ok := reader.(io.Closer); ok {
			defer func() { _ = closer.Close() }()
		}
		if hdr.Get("Content-Type") == "" {
			hdr.Set("Content-Type", "application/octet-stream")
		}
		w.WriteHeader(status)
		if !skipBody {
			_, _ = io.Copy(w, reader)
		}
		return nil

	case bodyStream:
		fn, _ := reflect.TypeAssert[func(http.ResponseWriter) error](outVal.FieldByIndex(p.bodyIndex))
		if fn == nil {
			w.WriteHeader(status)
			return nil
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		if p.hasStatus && int(outVal.FieldByIndex(p.statusIndex).Int()) != 0 {
			w.WriteHeader(status)
		}
		return fn(w)

	default:
		w.WriteHeader(status)
		return nil
	}
}
