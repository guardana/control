package slack

import "github.com/guardana/control/adapters/notifier"

const (
	// ErrHost is a URL of a host that is not Slack's.
	ErrHost notifier.Refusal = "the URL's host is neither hooks.slack.com nor a loopback IP address"
	// ErrTooLarge is a message over the size this package sends.
	ErrTooLarge notifier.Refusal = "the message is over 16384 bytes of JSON"
)
