package healthanswer

// Error is a refusal by this package, matched with errors.Is.
type Error string

// Error returns the refusal's text.
func (e Error) Error() string { return string(e) }

const (
	// ErrTooLarge is an answer of more than MaxBytes.
	ErrTooLarge Error = "health answer: over its bound"
	// ErrNoSchema is an answer with no schema member.
	ErrNoSchema Error = "health answer: it names no schema"
	// ErrSchema is an answer of another schema than Schema.
	ErrSchema Error = "health answer: a schema this build does not read"
	// ErrMalformed is an answer that is not Schema's one JSON object: a member
	// it does not have, one named twice, or a value of another type.
	ErrMalformed Error = "health answer: malformed"
)
