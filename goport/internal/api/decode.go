package api

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// The response checks work like the zod schemas in src/api/schemas.ts: unknown extra fields are
// allowed (the services add fields over time), but every field the app reads is either required or
// explicitly optional, and must have the right JSON type. Fields are wrapped in Req, Opt or Null.
// Decoding is one pass over the stream (encoding/json/v2) and never stops early; afterwards check() walks the fields in schema order and reports the
// first problem with its path, as zod does ("reports.0.gene.tax_id").

// fieldState is what the checker needs from a wrapped field.
type fieldState interface {
	state() (set bool, problem string, required bool, inner reflect.Value, badItems map[int]string)
}

// issue is what is wrong with a field: the field itself, or some of its list items. It is allocated
// only when something is wrong, so a well-formed response carries one nil pointer per field.
type issue struct {
	problem  string
	badItems map[int]string // list items that are null or of the wrong type, by index
}

// Req is a required field: absent or null is an error.
type Req[T any] struct {
	V     T
	set   bool
	issue *issue
}

// Opt is an optional field: it may be absent, but null is an error (zod's .optional()).
type Opt[T any] struct {
	V     T
	Set   bool
	issue *issue
}

// Null is a field that may be null or absent (zod's .nullable().optional()).
type Null[T any] struct {
	V       T
	Set     bool // present and not null
	present bool // present, null or not
	issue   *issue
}

// newIssue returns an issue for a problem or bad items, or nil when there is neither.
func newIssue(problem string, badItems map[int]string) *issue {
	if problem == "" && len(badItems) == 0 {
		return nil
	}
	return &issue{problem, badItems}
}

// parts returns the problem and bad items of a possibly nil issue.
func (i *issue) parts() (string, map[int]string) {
	if i == nil {
		return "", nil
	}
	return i.problem, i.badItems
}

// NullReq is a field that must be present but may be null (zod's .nullable()).
type NullReq[T any] struct{ Null[T] }

// decodeOptions accept what JSON.parse accepts: repeated member names (the last one wins) and
// invalid UTF-8 (read as U+FFFD). Member names are matched exactly, as in JavaScript.
var decodeOptions = json.JoinOptions(jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))

// kindFits reports whether a JSON value of kind k can fill a field of type t.
func kindFits(t reflect.Type, k jsontext.Kind) bool {
	if t == strNumType {
		return k == '"' || k == '0'
	}
	switch t.Kind() {
	case reflect.String:
		return k == '"'
	case reflect.Float64, reflect.Int, reflect.Int64:
		return k == '0'
	case reflect.Bool:
		return k == 't' || k == 'f'
	case reflect.Slice:
		return k == '['
	case reflect.Struct:
		return k == '{'
	}
	return false
}

// kindName is zod's name for the JSON kind that was received.
func kindName(k jsontext.Kind) string {
	switch k {
	case '"':
		return "string"
	case '0':
		return "number"
	case 't', 'f':
		return "boolean"
	case '[':
		return "array"
	case '{':
		return "object"
	case 'n':
		return "null"
	}
	return "undefined"
}

// readValue reads the next JSON value into v (an addressable T) in one pass over the stream. A value
// of the wrong kind is skipped and described instead of failing the decode, so decoding continues and
// the checker can report the first problem in schema order. A list is read item by item, so a null or
// wrongly typed item is reported at its own index.
func readValue(dec *jsontext.Decoder, v reflect.Value) (string, map[int]string, error) {
	t := v.Type()
	k := dec.PeekKind()
	if !kindFits(t, k) {
		if err := dec.SkipValue(); err != nil {
			return "", nil, err
		}
		return mismatch(t, kindName(k)), nil, nil
	}
	if t.Kind() != reflect.Slice {
		return "", nil, json.UnmarshalDecode(dec, v.Addr().Interface())
	}
	if _, err := dec.ReadToken(); err != nil { // [
		return "", nil, err
	}
	out := reflect.MakeSlice(t, 0, 4)
	var bad map[int]string
	for i := 0; dec.PeekKind() != ']'; i++ {
		item := reflect.New(t.Elem()).Elem()
		if ik := dec.PeekKind(); !kindFits(t.Elem(), ik) {
			if ik == jsontext.KindInvalid {
				_, err := dec.ReadToken() // reports the cached syntax error
				return "", nil, err
			}
			if err := dec.SkipValue(); err != nil {
				return "", nil, err
			}
			if bad == nil {
				bad = map[int]string{}
			}
			bad[i] = mismatch(t.Elem(), kindName(ik))
		} else if err := json.UnmarshalDecode(dec, item.Addr().Interface()); err != nil {
			return "", nil, err
		}
		out = reflect.Append(out, item)
	}
	if _, err := dec.ReadToken(); err != nil { // ]
		return "", nil, err
	}
	v.Set(out)
	return "", bad, nil
}

// readNull consumes a null.
func readNull(dec *jsontext.Decoder) error {
	_, err := dec.ReadToken()
	return err
}

// UnmarshalJSONFrom records the value or the problem; only broken JSON fails the decode.
func (r *Req[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	r.set = true
	if dec.PeekKind() == 'n' {
		r.issue = newIssue(mismatch(reflect.TypeOf(r.V), "null"), nil)
		return readNull(dec)
	}
	problem, bad, err := readValue(dec, reflect.ValueOf(&r.V).Elem())
	r.issue = newIssue(problem, bad)
	return err
}

// UnmarshalJSONFrom records the value or the problem.
func (o *Opt[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	o.Set = true
	if dec.PeekKind() == 'n' {
		o.issue = newIssue(mismatch(reflect.TypeOf(o.V), "null"), nil)
		return readNull(dec)
	}
	problem, bad, err := readValue(dec, reflect.ValueOf(&o.V).Elem())
	o.issue = newIssue(problem, bad)
	return err
}

// UnmarshalJSONFrom records the value (null allowed) or the problem.
func (n *Null[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	n.present = true
	if dec.PeekKind() == 'n' {
		return readNull(dec)
	}
	n.Set = true
	problem, bad, err := readValue(dec, reflect.ValueOf(&n.V).Elem())
	n.issue = newIssue(problem, bad)
	return err
}

// state implements fieldState.
func (r *Req[T]) state() (bool, string, bool, reflect.Value, map[int]string) {
	problem, bad := r.issue.parts()
	return r.set, problem, true, reflect.ValueOf(&r.V).Elem(), bad
}

// state implements fieldState.
func (o *Opt[T]) state() (bool, string, bool, reflect.Value, map[int]string) {
	problem, bad := o.issue.parts()
	return o.Set, problem, false, reflect.ValueOf(&o.V).Elem(), bad
}

// state implements fieldState.
func (n *Null[T]) state() (bool, string, bool, reflect.Value, map[int]string) {
	problem, bad := n.issue.parts()
	return n.Set, problem, false, reflect.ValueOf(&n.V).Elem(), bad
}

// state implements fieldState: absent is an error, null is fine.
func (n *NullReq[T]) state() (bool, string, bool, reflect.Value, map[int]string) {
	if !n.present {
		return false, "", true, reflect.ValueOf(&n.V).Elem(), nil
	}
	problem, bad := n.issue.parts()
	return n.Set, problem, false, reflect.ValueOf(&n.V).Elem(), bad
}

// mismatch is zod's message for a value of the wrong JSON type (a union just says "Invalid input").
func mismatch(t reflect.Type, received string) string {
	if t == strNumType {
		return "Invalid input"
	}
	return "Invalid input: expected " + typeName(t) + ", received " + received
}

// typeName is zod's name for a Go field type.
func typeName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Float64, reflect.Int, reflect.Int64:
		return "number"
	case reflect.Bool:
		return "boolean"
	case reflect.Slice:
		return "array"
	case reflect.Struct:
		return "object"
	}
	return t.Kind().String()
}

// StrNum is a value OrthoDB sends either as a number or as a numeric string.
type StrNum struct {
	Text   string
	Num    float64
	IsText bool
}

// strNumType is StrNum's type, for the kind checks.
var strNumType = reflect.TypeOf(StrNum{})

// UnmarshalJSONFrom reads a string or a number (readValue has already checked which).
func (s *StrNum) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	s.IsText = dec.PeekKind() == '"'
	if s.IsText {
		return json.UnmarshalDecode(dec, &s.Text)
	}
	return json.UnmarshalDecode(dec, &s.Num)
}

// path is a field path built only when a problem is reported (no allocation while all is well).
type path struct {
	parent *path
	name   string // a member name, or "" for a list index
	index  int
}

// String joins a path like zod: "a.0.b", or "(root)" for the top.
func (p *path) String() string {
	var parts []string
	for n := p; n != nil; n = n.parent {
		if n.name != "" {
			parts = append(parts, n.name)
		} else {
			parts = append(parts, strconv.Itoa(n.index))
		}
	}
	if len(parts) == 0 {
		return "(root)"
	}
	slices.Reverse(parts)
	return strings.Join(parts, ".")
}

// typeInfo is what the checker needs to know about a type, worked out once per type.
type typeInfo struct {
	wrapper bool        // *T is a fieldState (Req, Opt, Null, NullReq)
	fields  []fieldInfo // checked fields of a struct, in schema order
	walk    bool        // values of this type can hold a wrapper, so they must be walked
}

// fieldInfo is one checked struct field.
type fieldInfo struct {
	index int
	name  string
}

var (
	typeInfos      sync.Map // reflect.Type -> *typeInfo
	fieldStateType = reflect.TypeOf((*fieldState)(nil)).Elem()
)

// infoOf returns the cached typeInfo of t.
func infoOf(t reflect.Type) *typeInfo {
	if v, ok := typeInfos.Load(t); ok {
		return v.(*typeInfo)
	}
	ti := &typeInfo{wrapper: reflect.PointerTo(t).Implements(fieldStateType)}
	switch t.Kind() {
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name != "" && name != "-" && f.IsExported() {
				ti.fields = append(ti.fields, fieldInfo{i, name})
			}
		}
		ti.walk = ti.wrapper || len(ti.fields) > 0
	case reflect.Slice:
		ti.walk = infoOf(t.Elem()).walk
	}
	typeInfos.Store(t, ti)
	return ti
}

// check walks a decoded value and returns the first problem as "path: message", or "".
func check(v reflect.Value, at *path) string {
	ti := infoOf(v.Type())
	if !ti.walk {
		return ""
	}
	if ti.wrapper {
		set, problem, required, inner, badItems := v.Addr().Interface().(fieldState).state()
		if problem != "" {
			return at.String() + ": " + problem
		}
		if !set {
			if required {
				return at.String() + ": Invalid input: expected " + typeName(inner.Type()) + ", received undefined"
			}
			return ""
		}
		if inner.Kind() == reflect.Slice {
			return checkList(inner, at, badItems)
		}
		return check(inner, at)
	}
	switch v.Kind() {
	case reflect.Struct:
		for _, f := range ti.fields {
			if p := check(v.Field(f.index), &path{parent: at, name: f.name}); p != "" {
				return p
			}
		}
	case reflect.Slice:
		return checkList(v, at, nil)
	}
	return ""
}

// checkList checks list items in order; a bad item is reported where zod would report it.
func checkList(v reflect.Value, at *path, badItems map[int]string) string {
	walk := infoOf(v.Type().Elem()).walk
	if !walk && len(badItems) == 0 {
		return ""
	}
	for i := 0; i < v.Len(); i++ {
		if problem, bad := badItems[i]; bad {
			return (&path{parent: at, index: i}).String() + ": " + problem
		}
		if walk {
			if p := check(v.Index(i), &path{parent: at, index: i}); p != "" {
				return p
			}
		}
	}
	return ""
}

// validate decodes raw JSON into T in one pass and checks it; the error names the first problem.
func validate[T any](raw []byte, what string) (T, error) {
	var root Req[T]
	if err := json.Unmarshal(raw, &root, decodeOptions); err != nil {
		var zero T
		return zero, bad(fmt.Sprintf("%s response did not match the expected shape at (root): %s", what, err))
	}
	if p := check(reflect.ValueOf(&root).Elem(), nil); p != "" {
		return root.V, bad(fmt.Sprintf("%s response did not match the expected shape at %s", what, p))
	}
	return root.V, nil
}
