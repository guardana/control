package mcpsetup

import (
	"bytes"
	"fmt"
	"slices"
)

// Replace is the document with the named server's value replaced by entry,
// which is one JSON object as strict as the document and with no white space
// around it. Every byte outside that value is the document's own. The result
// is read again before it is returned, under the document's bounds: it is
// refused unless the servers are the same ones in the same order, the named one
// is entry and every other is spelled as it was.
func (d Document) Replace(at Place, server string, entry []byte) ([]byte, error) {
	before, err := d.entries(at)
	if err != nil {
		return nil, err
	}
	old, found := find(before, server)
	if !found {
		return nil, ErrNoServer
	}
	if _, err := ParseDocument(entry, d.maxBytes); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEntry, err)
	}
	if entry[0] != '{' || entry[len(entry)-1] != '}' {
		return nil, fmt.Errorf("%w: white space around it", ErrEntry)
	}
	out := slices.Concat(d.raw[:old.start], entry, d.raw[old.end:])
	if err := d.provedBy(out, at, server, entry); err != nil {
		return nil, err
	}
	return out, nil
}

// provedBy reads out as a file of its own and refuses it unless it holds
// d's servers with only the named one changed, to entry.
func (d Document) provedBy(out []byte, at Place, server string, entry []byte) error {
	changed, err := ParseDocument(out, d.maxBytes)
	if err != nil {
		return err
	}
	before, err := d.Servers(at)
	if err != nil {
		return err
	}
	after, err := changed.Servers(at)
	if err != nil {
		return err
	}
	same := slices.EqualFunc(before, after, func(b, a Server) bool {
		want := b.Value
		if b.Name == server {
			want = entry
		}
		return a.Name == b.Name && bytes.Equal(a.Value, want)
	})
	if !same {
		return ErrSplice
	}
	return nil
}
