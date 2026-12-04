package observe

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	observev1 "github.com/guardana/control/api/gen/go/guardana/control/observe/v1alpha1"
)

// processIDDomain separates a process's id from every other SHA-256 the
// product takes, a connection's and a span's among them.
const processIDDomain = "observation-id:process:1"

// MaxExecutableBytes bounds a process's executable path, as Linux bounds a
// path.
const MaxExecutableBytes = 4096

// ProcessID derives a process observation's id from its content: "obs-" and
// the first 32 lowercase hex digits of SHA-256 over the domain, the tenant,
// project and source ids, the event time's seconds and nanos, the process id,
// the parent process id, the executable and the user. Each is preceded by its
// length as eight big-endian bytes, and a number is written in decimal. A
// process read twice keeps its id, and two that differ in any of these do not
// share one.
func ProcessID(o *observev1.Observation) string {
	p, t := o.GetProcess(), o.GetEventTime()
	return contentID(
		processIDDomain,
		o.GetTenantId(), o.GetProjectId(), o.GetSource().GetSourceId(),
		strconv.FormatInt(t.GetSeconds(), 10), strconv.FormatInt(int64(t.GetNanos()), 10),
		strconv.FormatUint(uint64(p.GetPid()), 10), strconv.FormatUint(uint64(p.GetPpid()), 10),
		o.GetSubject().GetName(), p.GetUser(),
	)
}

// ValidExecutable reports a path a process subject may name: absolute, left
// as it is by path.Clean, naming more than the root, at most
// MaxExecutableBytes of printable runes, with no element that is blank,
// starts or ends with a rune that prints blank, or starts with a mark, so
// that no element prints as nothing or as part of its neighbour. It compares
// bytes and normalises nothing.
func ValidExecutable(s string) bool {
	if !strings.HasPrefix(s, "/") || len(s) > MaxExecutableBytes {
		return false
	}
	for _, r := range s {
		if !printable(r) {
			return false
		}
	}
	for _, elem := range strings.Split(s[1:], "/") {
		if !executableElement(elem) {
			return false
		}
	}
	return true
}

func executableElement(elem string) bool {
	if elem == "" || elem == "." || elem == ".." {
		return false
	}
	first, _ := utf8.DecodeRuneInString(elem)
	last, _ := utf8.DecodeLastRuneInString(elem)
	return !PrintsBlank(first) && !PrintsBlank(last) && !unicode.Is(unicode.M, first)
}

// PrintsBlank reports a rune that prints as empty space or as nothing, so
// that text holding it can look like other text: white space; the Hangul
// fillers and the blank Braille pattern, which are letters and symbols that
// unicode.IsSpace does not name; the other default-ignorable code points,
// such as the combining grapheme joiner; and the variation selectors.
func PrintsBlank(r rune) bool {
	switch r {
	case '\u115F', '\u1160', '\u3164', '\uFFA0', '\u2800':
		return true
	}
	return unicode.IsSpace(r) || unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// checkProcess holds an observation whose subject is a process to the one
// form an importer writes: a process member, no trace, span or run, basis
// none, stage indirect, an event time, an executable ValidExecutable takes, a
// user that is copyable text or empty, none of the members a span's
// observation fills, and the id of its content.
func checkProcess(o *observev1.Observation) error {
	p := o.GetProcess()
	switch {
	case p == nil:
		return fmt.Errorf("%w: process: required for a subject of kind %s", ErrLine, observev1.SubjectKind_SUBJECT_KIND_PROCESS)
	case o.GetConnection() != nil:
		return fmt.Errorf("%w: connection: set on a subject of kind %s", ErrLine, observev1.SubjectKind_SUBJECT_KIND_PROCESS)
	}
	if err := checkUnattributed(o, "process"); err != nil {
		return err
	}
	if name := o.GetSubject().GetName(); !ValidExecutable(name) {
		return fmt.Errorf("%w: subject.name: %s is not an absolute, clean path of at most %d bytes whose elements print",
			ErrLine, quoted(name, MaxTextBytes), MaxExecutableBytes)
	}
	if u := p.GetUser(); u != "" && !CopyableText(u) {
		return fmt.Errorf("%w: process.user: not text a record keeps", ErrLine)
	}
	if member := spanMember(o); member != "" {
		return fmt.Errorf("%w: %s: set on a process", ErrLine, member)
	}
	if o.GetObservationId() != ProcessID(o) {
		return fmt.Errorf("%w: observation_id: %s is not the id of its process's content",
			ErrLine, quoted(o.GetObservationId(), maxIdentifierBytes))
	}
	return nil
}
