package change

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/guardana/control/internal/mcpsetup"
)

// format is one kind of document this package writes and reads, and its
// refusals. None of them quotes a document.
type format struct {
	kind     string
	maxBytes int

	tooLarge, otherKind, malformed Error
}

// write is the document as read takes it, refused when it is over the bound.
func (f format) write(document any) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(document); err != nil {
		return nil, f.malformed.of("a value no document can hold")
	}
	if out.Len() > f.maxBytes {
		return nil, fmt.Errorf("%w: over %d bytes", f.tooLarge, f.maxBytes)
	}
	return out.Bytes(), nil
}

// read decodes one document of the kind into the value into points to, and
// refuses any whose members are not exactly those the value is written with.
func (f format) read(raw []byte, into any) error {
	if len(raw) > f.maxBytes {
		return fmt.Errorf("%w: over %d bytes", f.tooLarge, f.maxBytes)
	}
	if _, err := mcpsetup.ParseDocument(raw, f.maxBytes); err != nil {
		return fmt.Errorf("%w: %w", f.malformed, err)
	}
	if err := f.checkKind(raw); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return f.malformed.of("a value of another kind than its member takes")
	}
	if same, err := saysAll(raw, into); err != nil || !same {
		return f.malformed.of("a member the format does not have, or one missing, in another case or with no value")
	}
	return nil
}

// checkKind refuses a document of another kind, naming the kind when it is
// spelled as one.
func (f format) checkKind(raw []byte) error {
	var head map[string]json.RawMessage
	if err := json.Unmarshal(raw, &head); err != nil {
		return f.malformed.of("not an object")
	}
	var kind string
	if json.Unmarshal(head["kind"], &kind) != nil || kind == "" {
		return f.malformed.of("no kind")
	}
	switch {
	case kind == f.kind:
		return nil
	case len(kind) > 64 || !only(kind, "abcdefghijklmnopqrstuvwxyz0123456789-/."):
		return f.otherKind
	}
	return fmt.Errorf("%w: it is %s", f.otherKind, kind)
}

// saysAll reports whether raw holds the members document is written with and
// no other. The decoder alone passes over a member it does not know and takes
// a name in another case, null for any value, an absent member for an empty
// one and more than one spelling of the same bytes in base64.
func saysAll(raw []byte, document any) (bool, error) {
	written, err := json.Marshal(document)
	if err != nil {
		return false, err
	}
	var given, own any
	if err := errors.Join(json.Unmarshal(raw, &given), json.Unmarshal(written, &own)); err != nil {
		return false, err
	}
	return reflect.DeepEqual(given, own), nil
}
