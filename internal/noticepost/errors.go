package noticepost

// Error is a refusal by this package, matched with errors.Is. They are
// constants, so no other code in the binary can reassign one and turn a
// refusal into a pass.
type Error string

// Error returns the refusal's text.
func (e Error) Error() string { return string(e) }

// The refusals' texts begin with "notify", since an operator reads them from
// that command and matches its log on them.
const (
	// ErrNotLoopback is a plain http webhook whose address is not loopback.
	ErrNotLoopback Error = "notify: plain http goes only to a loopback address"
	// ErrCredential is a credential file refused: a link, not this
	// account's, reachable by the group or others, empty or malformed.
	ErrCredential Error = "notify: the credential file is refused"
)
