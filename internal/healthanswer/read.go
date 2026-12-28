package healthanswer

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"

	"github.com/guardana/control/internal/policy/strictjson"
)

// MaxBytes bounds one health answer.
const MaxBytes = 1 << 20

// Read reads one health answer from r as Parse does, taking no more from it
// than it needs to refuse an answer over MaxBytes.
func Read(r io.Reader) (Answer, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return Answer{}, fmt.Errorf("reading the health answer: %w", err)
	}
	return Parse(raw)
}

// Parse reads raw as one health answer of Schema. The schema is judged before
// any other member, so an answer of another one is refused by its number and
// not by what it added.
func Parse(raw []byte) (Answer, error) {
	if len(raw) > MaxBytes {
		return Answer{}, fmt.Errorf("%w of %d bytes", ErrTooLarge, MaxBytes)
	}
	top, err := strictjson.ReadObject(raw)
	if err != nil {
		return Answer{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	named, ok := top["schema"]
	if !ok {
		return Answer{}, ErrNoSchema
	}
	schema, ok := strictjson.String(named)
	switch {
	case !ok:
		return Answer{}, fmt.Errorf("%w: schema is not a string", ErrMalformed)
	case schema != Schema:
		return Answer{}, fmt.Errorf("%w: schema %.32q, this build reads %q", ErrSchema, schema, Schema)
	}
	if err := members(raw, reflect.TypeFor[Answer](), ""); err != nil {
		return Answer{}, err
	}
	var a Answer
	if err := json.Unmarshal(raw, &a); err != nil {
		return Answer{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	return a, nil
}

// members refuses, at any depth of raw, what decoding into t would pass over
// or read as zero: a member t does not have by its exact name, a member named
// twice, and a null inside a map or a list. at is raw's place, for the error.
func members(raw json.RawMessage, t reflect.Type, at string) error {
	if string(raw) == "null" {
		return nil
	}
	switch t.Kind() {
	case reflect.Struct:
		return eachMember(raw, at, func(name string, value json.RawMessage) error {
			ft, ok := memberType(t, name)
			if !ok {
				return fmt.Errorf("%w: schema %q has no member %.64q%s", ErrMalformed, Schema, name, in(at))
			}
			return members(value, ft, under(at, name))
		})
	case reflect.Map:
		return eachMember(raw, at, func(_ string, value json.RawMessage) error {
			return item(value, t.Elem(), at)
		})
	case reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return fmt.Errorf("%w: %s is not a list", ErrMalformed, at)
		}
		for _, value := range items {
			if err := item(value, t.Elem(), at); err != nil {
				return err
			}
		}
	}
	return nil
}

// item is members of one value of the map or list at.
func item(value json.RawMessage, t reflect.Type, at string) error {
	if string(value) == "null" {
		return fmt.Errorf("%w: a null in %s", ErrMalformed, at)
	}
	return members(value, t, at)
}

// eachMember hands do each member of the object raw, in the order of their
// names, so one answer is always refused by the same member.
func eachMember(raw json.RawMessage, at string, do func(string, json.RawMessage) error) error {
	o, err := strictjson.ReadObject(raw)
	if err != nil {
		return fmt.Errorf("%w%s: %w", ErrMalformed, in(at), err)
	}
	for _, name := range slices.Sorted(maps.Keys(o)) {
		if err := do(name, o[name]); err != nil {
			return err
		}
	}
	return nil
}

// memberType is the type of t's field for the member name.
func memberType(t reflect.Type, name string) (reflect.Type, bool) {
	for i := range t.NumField() {
		if f := t.Field(i); f.Tag.Get("json") == name {
			return f.Type, true
		}
	}
	return nil, false
}

func in(at string) string {
	if at == "" {
		return ""
	}
	return " in " + at
}

func under(at, name string) string {
	if at == "" {
		return name
	}
	return at + "." + name
}
