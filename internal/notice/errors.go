package notice

// Error is a refusal by this package, matched with errors.Is. They are
// constants, so no other code in the binary can reassign one and turn a
// refusal into a pass.
type Error string

// Error returns the refusal's text.
func (e Error) Error() string { return string(e) }

// The refusals' texts begin with "notify", since an operator reads them from
// that command and matches its log on them.
const (
	// ErrNotice is a line that is not a notifier/v1alpha1 notice.
	ErrNotice Error = "notify: not a notifier/v1alpha1 notice"
)
