package authzen

import (
	"errors"
	"net/http"
	"net/textproto"
	"strings"
	"sync/atomic"
)

// requestIDHeader is the identifier's name as net/http spells it once parsed.
const requestIDHeader = "X-Request-Id"

// identity is what the request identifiers in one header or trailer say.
type identity int

const (
	// idOther is any identifier but the one sent, once, under its own name.
	idOther identity = iota
	idAbsent
	idSent
)

// identify judges every field of h that names a request against sent. The
// parser keeps a name with a space in it as it came, so a misspelled
// identifier has to be looked for: read as absent, it would let an answer that
// names another question through.
func identify(h http.Header, sent string) identity {
	found := idAbsent
	for name, values := range h {
		switch {
		case !namesRequest(name) || len(values) == 0:
		case name != requestIDHeader || len(values) != 1 || values[0] != sent:
			return idOther
		default:
			found = idSent
		}
	}
	return found
}

// namesRequest reports whether name is the identifier's.
func namesRequest(name string) bool { return spells(name, requestIDHeader) }

// spells reports whether name is header once spaces, tabs and case are out of
// it. The parser keeps a name with a space in it as it came.
func spells(name, header string) bool {
	return strings.EqualFold(strings.NewReplacer(" ", "", "\t", "").Replace(name), header)
}

// maxInterim bounds the interim answers before the one to a question. The
// transport's own bound on their size ends where a caller is handed each.
const maxInterim = 16

var (
	errInterimNamed = errors.New("an interim answer names a request")
	errInterimBound = errors.New("too many interim answers")
)

// interim reads the 1xx answers of one exchange. One that names a request,
// even the one asked, ends it: no decision point has a reason to send that.
type interim struct {
	seen  int
	named atomic.Bool
}

func (i *interim) got(_ int, h textproto.MIMEHeader) error {
	if identify(http.Header(h), "") != idAbsent {
		i.named.Store(true)
		return errInterimNamed
	}
	if i.seen++; i.seen > maxInterim {
		return errInterimBound
	}
	return nil
}
