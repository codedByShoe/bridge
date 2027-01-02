package tsgen

import (
	"encoding"
	"fmt"
	"io"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/codedbyshoe/bridge/httpx"
)

const httpxPkgPath = "github.com/codedbyshoe/bridge/httpx"

var (
	tsTypeInterface   = reflect.TypeFor[TSType]()
	timeType          = reflect.TypeFor[time.Time]()
	durationType      = reflect.TypeFor[time.Duration]()
	ioReaderType      = reflect.TypeFor[io.Reader]()
	byteSliceType     = reflect.TypeFor[[]byte]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

type declKind uint8

const (
	declInterface declKind = iota
	declTypeAlias
)

type propSpec struct {
	name     string
	tsType   string
	optional bool
}

type typeDecl struct {
	kind      declKind
	name      string
	props     []propSpec
	aliasExpr string
}

type responseMode uint8

const (
	respVoid responseMode = iota
	respJSON
	respText
	respBinary
)

type paramBinding struct {
	wireName string
	propName string
	location httpx.ParamLocation
	tsType   string
	optional bool
	isRest   bool
}

type operationSpec struct {
	opID         string
	method       string
	pattern      string
	paramsType   string
	allParamsOpt bool
	params       []paramBinding
	hasBody      bool
	bodyType     string
	bodyOptional bool
	rawBody      bool
	respMode     responseMode
	respType     string
}

type schemaBuilder struct {
	customMap  map[reflect.Type]string
	namedTypes map[reflect.Type]string
	usedNames  map[string]reflect.Type
	decls      map[string]typeDecl
	declOrder  []string
}

func newSchemaBuilder(cfg Config) *schemaBuilder {
	custom := make(map[reflect.Type]string, len(cfg.TypeMappings))
	for k, v := range cfg.TypeMappings {
		if k != nil && strings.TrimSpace(v) != "" {
			custom[k] = strings.TrimSpace(v)
		}
	}
	return &schemaBuilder{
		customMap:  custom,
		namedTypes: make(map[reflect.Type]string),
		usedNames:  make(map[string]reflect.Type),
		decls:      make(map[string]typeDecl),
	}
}

func (b *schemaBuilder) orderedDecls() []typeDecl {
	names := slices.Clone(b.declOrder)
	slices.Sort(names)
	out := make([]typeDecl, 0, len(names))
	for _, n := range names {
		out = append(out, b.decls[n])
	}
	return out
}

func (b *schemaBuilder) collectRoutes(routes []httpx.RouteInfo) ([]operationSpec, error) {
	seenOps := make(map[string]string, len(routes))
	ops := make([]operationSpec, 0, len(routes))

	for _, rt := range routes {
		opID := strings.TrimSpace(rt.OperationID)
		if opID == "" {
			return nil, fmt.Errorf("tsgen: route %s %s has empty OperationID", rt.Method, rt.Pattern)
		}
		if prev, exists := seenOps[opID]; exists {
			return nil, fmt.Errorf(
				"tsgen: duplicate OperationID %q on %s %s and %s (use httpx.WithOperationID to disambiguate)",
				opID, rt.Method, rt.Pattern, prev,
			)
		}
		seenOps[opID] = rt.Method + " " + rt.Pattern

		pascalOp := upperFirst(opID)
		op := operationSpec{
			opID:    opID,
			method:  rt.Method,
			pattern: rt.Pattern,
		}

		// 1. Collect path, query, and header parameters (cookies are handled by transport)
		var paramProps []propSpec
		allOpt := true
		for _, p := range rt.Params {
			if p.Location == httpx.ParamCookie {
				continue
			}
			tsParamType := b.resolveParamType(p.Type)
			opt := !p.Required
			if !opt {
				allOpt = false
			}
			isRest := p.Location == httpx.ParamPath && strings.Contains(rt.Pattern, "{"+p.Name+"...}")

			paramProps = append(paramProps, propSpec{
				name:     p.Name,
				tsType:   tsParamType,
				optional: opt,
			})
			op.params = append(op.params, paramBinding{
				wireName: p.Name,
				propName: p.Name,
				location: p.Location,
				tsType:   tsParamType,
				optional: opt,
				isRest:   isRest,
			})
		}

		if len(paramProps) > 0 {
			paramsInterfaceName := b.reserveUniqueName(pascalOp+"Params", nil)
			b.addDecl(typeDecl{
				kind:  declInterface,
				name:  paramsInterfaceName,
				props: paramProps,
			})
			op.paramsType = paramsInterfaceName
			op.allParamsOpt = allOpt
		}

		// 2. Request body
		if rt.RawBody {
			op.hasBody = true
			op.rawBody = true
			op.bodyType = "BodyInit"
			op.bodyOptional = rt.BodyOptional
		} else if rt.RequestBody != nil {
			op.hasBody = true
			op.bodyOptional = rt.BodyOptional
			op.bodyType = b.resolveTopLevelBodyType(rt.RequestBody, pascalOp+"Request")
		}

		// 3. Response body
		switch {
		case rt.ResponseBody == nil || rt.DefaultStatus == 204:
			op.respMode = respVoid
			op.respType = "void"
		case rt.ResponseBody == byteSliceType || rt.ResponseBody.Implements(ioReaderType):
			op.respMode = respBinary
			op.respType = "ArrayBuffer"
		case rt.ResponseBody.Kind() == reflect.String && !b.hasCustomMapping(rt.ResponseBody):
			op.respMode = respText
			op.respType = "string"
		default:
			op.respMode = respJSON
			op.respType = b.resolveTopLevelBodyType(rt.ResponseBody, pascalOp+"Response")
		}

		ops = append(ops, op)
	}

	return ops, nil
}

func (b *schemaBuilder) hasCustomMapping(t reflect.Type) bool {
	if _, ok := b.customMap[t]; ok {
		return true
	}
	if t.Kind() == reflect.Pointer {
		return false
	}
	return reflect.PointerTo(t).Implements(tsTypeInterface)
}

func (b *schemaBuilder) resolveTopLevelBodyType(t reflect.Type, anonymousHint string) string {
	if t.Kind() == reflect.Struct && t.Name() == "" && !b.hasCustomMapping(t) && t != timeType {
		declName := b.reserveUniqueName(anonymousHint, nil)
		props := b.collectStructProps(t)
		b.addDecl(typeDecl{
			kind:  declInterface,
			name:  declName,
			props: props,
		})
		return declName
	}
	return b.resolveJSONType(t)
}

func (b *schemaBuilder) resolveParamType(t reflect.Type) string {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if mapped, ok := b.applyCustomOrTSType(t); ok {
		return mapped
	}
	if t == timeType || t == durationType {
		return "string"
	}
	if t.Kind() == reflect.Slice && t != byteSliceType {
		elem := b.resolveParamType(t.Elem())
		return wrapArrayElem(elem)
	}
	if t.Implements(textMarshalerType) || reflect.PointerTo(t).Implements(textMarshalerType) {
		if t.Kind() != reflect.Struct || t == timeType {
			return b.resolveScalarKind(t.Kind(), "string")
		}
		return "string"
	}
	return b.resolveScalarKind(t.Kind(), "string")
}

func (b *schemaBuilder) resolveJSONType(t reflect.Type) string {
	if mapped, ok := b.applyCustomOrTSType(t); ok {
		return mapped
	}

	if elemType, isPatch := unwrapHttpxPatchType(t); isPatch {
		inner := b.resolveJSONType(elemType)
		if inner == "unknown" || strings.HasSuffix(inner, " | null") {
			return inner
		}
		return inner + " | null"
	}

	if t == timeType {
		return "string"
	}
	if t == byteSliceType {
		return "string"
	}

	switch t.Kind() {
	case reflect.Pointer:
		inner := b.resolveJSONType(t.Elem())
		if inner == "unknown" {
			return "unknown"
		}
		return inner + " | null"

	case reflect.Slice, reflect.Array:
		elem := b.resolveJSONType(t.Elem())
		return wrapArrayElem(elem)

	case reflect.Map:
		keyType := "string"
		if kMapped, ok := b.applyCustomOrTSType(t.Key()); ok && kMapped != "string" {
			return fmt.Sprintf("Partial<Record<%s, %s>>", kMapped, b.resolveJSONType(t.Elem()))
		}
		return fmt.Sprintf("Record<%s, %s>", keyType, b.resolveJSONType(t.Elem()))

	case reflect.Struct:
		if t.Implements(textMarshalerType) || reflect.PointerTo(t).Implements(textMarshalerType) {
			return "string"
		}
		if t.Name() == "" {
			return formatInlineObject(b.collectStructProps(t))
		}
		if existing, ok := b.namedTypes[t]; ok {
			return existing
		}
		tsName := b.assignStructTypeName(t)
		b.namedTypes[t] = tsName
		props := b.collectStructProps(t)
		b.addDecl(typeDecl{
			kind:  declInterface,
			name:  tsName,
			props: props,
		})
		return tsName

	case reflect.Interface:
		return "unknown"

	default:
		return b.resolveScalarKind(t.Kind(), "unknown")
	}
}

func (b *schemaBuilder) applyCustomOrTSType(t reflect.Type) (string, bool) {
	if custom, ok := b.customMap[t]; ok {
		return custom, true
	}
	if t.Kind() == reflect.Pointer {
		return "", false
	}

	var expr string
	if reflect.PointerTo(t).Implements(tsTypeInterface) {
		if val, ok := reflect.TypeAssert[TSType](reflect.New(t)); ok {
			expr = strings.TrimSpace(val.TSType())
		}
	}

	if expr == "" {
		return "", false
	}

	if t.Name() == "" {
		return expr, true
	}
	if existing, ok := b.namedTypes[t]; ok {
		return existing, true
	}

	aliasName := b.assignStructTypeName(t)
	b.namedTypes[t] = aliasName
	b.addDecl(typeDecl{
		kind:      declTypeAlias,
		name:      aliasName,
		aliasExpr: expr,
	})
	return aliasName, true
}

func (b *schemaBuilder) collectStructProps(t reflect.Type) []propSpec {
	var props []propSpec
	seen := make(map[string]bool)

	var walk func(st reflect.Type)
	walk = func(st reflect.Type) {
		for f := range st.Fields() {
			if !f.IsExported() {
				if f.Anonymous && f.Tag.Get("json") != "-" {
					ft := f.Type
					if ft.Kind() == reflect.Pointer {
						ft = ft.Elem()
					}
					if ft.Kind() == reflect.Struct && ft != timeType && !b.hasCustomMapping(ft) {
						walk(ft)
					}
				}
				continue
			}

			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}

			namePart, opts := splitJSONTag(tag)
			isInline := hasTagOption(opts, "inline") || (f.Anonymous && namePart == "")
			if isInline {
				ft := f.Type
				if ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if ft.Kind() == reflect.Struct && ft != timeType && !b.hasCustomMapping(ft) {
					walk(ft)
					continue
				}
			}

			wireName := namePart
			if wireName == "" {
				wireName = f.Name
			}
			if seen[wireName] {
				continue
			}
			seen[wireName] = true

			_, isPatch := unwrapHttpxPatchType(f.Type)
			optional := isPatch || hasTagOption(opts, "omitzero") || hasTagOption(opts, "omitempty")
			tsFieldType := b.resolveFieldJSONType(f.Type, opts)

			props = append(props, propSpec{
				name:     wireName,
				tsType:   tsFieldType,
				optional: optional,
			})
		}
	}

	walk(t)
	return props
}

func (b *schemaBuilder) resolveFieldJSONType(ft reflect.Type, opts []string) string {
	stringified := hasTagOption(opts, "string") || hasTagOptionPrefix(opts, "format:")
	if elemType, isPatch := unwrapHttpxPatchType(ft); isPatch {
		base := elemType
		if base.Kind() == reflect.Pointer {
			base = base.Elem()
		}
		if stringified && isNumericOrBoolOrTime(base) {
			return "string | null"
		}
		inner := b.resolveJSONType(elemType)
		if inner == "unknown" || strings.HasSuffix(inner, " | null") {
			return inner
		}
		return inner + " | null"
	}
	if stringified {
		base := ft
		isPtr := false
		if base.Kind() == reflect.Pointer {
			isPtr = true
			base = base.Elem()
		}
		if isNumericOrBoolOrTime(base) {
			if isPtr {
				return "string | null"
			}
			return "string"
		}
	}
	return b.resolveJSONType(ft)
}

func (b *schemaBuilder) resolveScalarKind(k reflect.Kind, fallback string) string {
	switch k {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number"
	default:
		return fallback
	}
}

func (b *schemaBuilder) assignStructTypeName(t reflect.Type) string {
	base := sanitizeGoTypeName(t.Name())
	if base == "" {
		base = "AnonymousObject"
	}
	if prev, occupied := b.usedNames[base]; !occupied || prev == t {
		b.usedNames[base] = t
		return base
	}

	pkgPrefix := upperFirst(sanitizeIdentifier(path.Base(t.PkgPath())))
	candidate := pkgPrefix + base
	return b.reserveUniqueName(candidate, t)
}

func (b *schemaBuilder) reserveUniqueName(base string, owner reflect.Type) string {
	name := base
	for n := 2; ; n++ {
		prev, occupied := b.usedNames[name]
		if !occupied || (owner != nil && prev == owner) {
			b.usedNames[name] = owner
			return name
		}
		name = fmt.Sprintf("%s%d", base, n)
	}
}

func (b *schemaBuilder) addDecl(d typeDecl) {
	if _, exists := b.decls[d.name]; !exists {
		b.declOrder = append(b.declOrder, d.name)
	}
	b.decls[d.name] = d
}

func sanitizeGoTypeName(raw string) string {
	if raw == "" {
		return ""
	}
	// Convert generic type names such as "Page[github.com/app/users.User]" into "PageUser".
	before, after, ok := strings.Cut(raw, "[")
	if !ok {
		return upperFirst(sanitizeIdentifier(raw))
	}

	outer := upperFirst(sanitizeIdentifier(before))
	innerRaw := strings.TrimSuffix(after, "]")
	var parts []string
	parts = append(parts, outer)

	for arg := range strings.SplitSeq(innerRaw, ",") {
		arg = strings.TrimSpace(arg)
		arg = strings.TrimLeft(arg, "*")
		if slash := strings.LastIndexByte(arg, '/'); slash >= 0 {
			arg = arg[slash+1:]
		}
		if dot := strings.LastIndexByte(arg, '.'); dot >= 0 {
			arg = arg[dot+1:]
		}
		clean := upperFirst(sanitizeIdentifier(arg))
		if clean != "" {
			parts = append(parts, clean)
		}
	}
	return strings.Join(parts, "")
}

func sanitizeIdentifier(s string) string {
	var b strings.Builder
	capNext := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			if b.Len() == 0 && unicode.IsDigit(r) {
				b.WriteByte('_')
			}
			if capNext {
				b.WriteRune(unicode.ToUpper(r))
				capNext = false
			} else {
				b.WriteRune(r)
			}
		} else {
			capNext = true
		}
	}
	return b.String()
}

func splitJSONTag(tag string) (string, []string) {
	if tag == "" {
		return "", nil
	}
	parts := strings.Split(tag, ",")
	return parts[0], parts[1:]
}

func hasTagOption(opts []string, target string) bool {
	return slices.Contains(opts, target)
}

func hasTagOptionPrefix(opts []string, prefix string) bool {
	for _, o := range opts {
		if strings.HasPrefix(o, prefix) {
			return true
		}
	}
	return false
}

func isNumericOrBoolOrTime(t reflect.Type) bool {
	if t == timeType || t == durationType {
		return true
	}
	switch t.Kind() {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func wrapArrayElem(elem string) string {
	if strings.Contains(elem, " | ") || strings.Contains(elem, " & ") {
		return "(" + elem + ")[]"
	}
	return elem + "[]"
}

func formatInlineObject(props []propSpec) string {
	if len(props) == 0 {
		return "Record<string, never>"
	}
	var b strings.Builder
	b.WriteString("{ ")
	for i, p := range props {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(formatPropKey(p.name))
		if p.optional {
			b.WriteByte('?')
		}
		b.WriteString(": ")
		b.WriteString(p.tsType)
	}
	b.WriteString(" }")
	return b.String()
}

func unwrapHttpxPatchType(t reflect.Type) (reflect.Type, bool) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t.PkgPath() != httpxPkgPath || !strings.HasPrefix(t.Name(), "Patch[") {
		return nil, false
	}
	valField, ok := t.FieldByName("Value")
	if !ok {
		return nil, false
	}
	return valField.Type, true
}

func upperFirst(s string) string {
	runes := []rune(s)
	if len(runes) == 0 {
		return ""
	}
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}
