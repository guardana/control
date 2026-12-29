package notifiersuite

// Error is a refusal by this package, matched with errors.Is.
type Error string

// Error returns the refusal's text.
func (e Error) Error() string { return string(e) }

const (
	// ErrSuite is a case file this runner does not read whole: a rule, a
	// behaviour or a member it does not know, or no case at all.
	ErrSuite Error = "the notifier suite cannot be run"
	// ErrOptions is a run that cannot be made as asked.
	ErrOptions Error = "the run cannot be made"
	// ErrPlaceholder is an argument holding a placeholder the service does
	// not have, or arguments without one it needs.
	ErrPlaceholder Error = "the program's arguments are refused"
	// ErrUnsupported is a platform whose process groups cannot be ended.
	ErrUnsupported Error = "a program cannot be held to its limit on this platform"
)
