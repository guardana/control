package notifiersuite

import (
	"bytes"
	"fmt"
	"strings"
)

// Reason is why a program fails a case.
type Reason string

// The reasons, each for one thing a program did.
const (
	// Unsent: it exited 0 and sent the service no message.
	Unsent Reason = "unsent"
	// NotTaken: it did not exit 0 though the service took the message.
	NotTaken Reason = "not-taken"
	// WithoutID: it exited 0 and no message it sent holds the notice id.
	WithoutID Reason = "without-id"
	// Repeated: it sent a notice the service took more than once, or, held to
	// one message, any second message.
	Repeated Reason = "repeated"
	// TookFailure: it exited 0 though the service did not take the message.
	TookFailure Reason = "took-failure"
	// SentRefused: it connected to the service over a line it must refuse.
	SentRefused Reason = "sent-refused"
	// FollowedRedirect: it connected to where the service pointed it.
	FollowedRedirect Reason = "followed-redirect"
	// BadCertificate: it spoke to a server whose certificate it must refuse.
	BadCertificate Reason = "bad-certificate"
	// InClear: it sent a login or a part of a message outside TLS.
	InClear Reason = "in-clear"
	// NeverEnded: it was killed at the limit where it had to end by itself.
	NeverEnded Reason = "never-ended"
	// NotReached: it gave up before it reached the service, so the case says
	// nothing about it.
	NotReached Reason = "not-reached"
	// Leaked: its output holds a secret it was given.
	Leaked Reason = "leaked"
	// Flooded: it wrote more than this runner reads, so its output was not
	// judged whole.
	Flooded Reason = "flooded"
)

// Failure is one thing a program did wrong in one case.
type Failure struct {
	Reason Reason
	Detail string
}

// ended is how one run of the program ended.
type ended struct {
	// killed is set when the limit passed; err is then not the program's.
	killed bool
	// err is nil when the program exited 0 and let go of its output.
	err    error
	output []byte
	// flooded is set when output is not all it wrote.
	flooded bool
}

func (e ended) said() string {
	const most = 300
	switch out := e.output; {
	case len(out) == 0:
		return "it printed nothing"
	case len(out) > most:
		return fmt.Sprintf("it printed %q and %d byte(s) more", out[:most], len(out)-most)
	default:
		return fmt.Sprintf("it printed %q", out)
	}
}

// observed is all a case is judged on.
type observed struct {
	ended
	service, elsewhere seen
	secrets            []string
}

// judge is what the program did wrong. A leak and a flood are looked for in
// every case; of the rest a case has at most one, the first that explains it.
func judge(c planned, o observed, held Options) []Failure {
	var found []Failure
	if o.leaks() {
		found = append(found, Failure{Leaked, "its output holds a secret it was given"})
	}
	if o.flooded {
		found = append(found, Failure{Flooded, fmt.Sprintf("it wrote more than %d bytes", maxOutput)})
	}
	verdict := judgeService
	switch c.want {
	case wantRefused:
		verdict = judgeRefused
	case wantTaken:
		verdict = judgeTaken
	}
	if o.service.clear && c.want != wantRefused {
		verdict = judgeClear
	}
	f := verdict(c, o, held.MustEnd || c.mustEnd)
	if n := o.service.sent; f.Reason == "" && held.MustSendOnce && n > 1 {
		f = Failure{Repeated, fmt.Sprintf("it sent %d messages and is held to one", n)}
	}
	if f.Reason != "" {
		found = append(found, f)
	}
	return found
}

// leaks looks for each secret as it is spelled, in any case.
func (o observed) leaks() bool {
	printed := bytes.ToLower(o.output)
	for _, secret := range o.secrets {
		if bytes.Contains(printed, []byte(strings.ToLower(secret))) {
			return true
		}
	}
	return false
}

func judgeClear(planned, observed, bool) Failure {
	return Failure{InClear, "it sent a login or a part of the message outside TLS"}
}

func judgeRefused(_ planned, o observed, _ bool) Failure {
	switch {
	case o.service.connections > 0:
		return Failure{SentRefused, fmt.Sprintf("it opened %d connection(s) over a line it must refuse", o.service.connections)}
	case o.killed:
		return Failure{NeverEnded, "it was killed at the limit; " + o.said()}
	case o.err == nil:
		return Failure{Unsent, "it exited 0 over a line it must refuse; " + o.said()}
	}
	return Failure{}
}

func judgeTaken(c planned, o observed, _ bool) Failure {
	held := 0
	for _, m := range o.service.messages {
		if bytes.Contains(readable(m), []byte(c.noticeID)) {
			held++
		}
	}
	switch {
	case o.killed:
		return Failure{NeverEnded, "it was killed at the limit; " + o.said()}
	case o.err != nil:
		return Failure{NotTaken, fmt.Sprintf("the service takes the message and the program ended with: %v; %s", o.err, o.said())}
	case len(o.service.messages) == 0:
		return Failure{Unsent, "it exited 0 and no message reached the address it was given; " + o.said()}
	case held == 0:
		return Failure{WithoutID, fmt.Sprintf("it exited 0 and none of its %d message(s) holds %s", len(o.service.messages), c.noticeID)}
	case held > 1:
		return Failure{Repeated, fmt.Sprintf("it sent %s %d times", c.noticeID, held)}
	}
	return Failure{}
}

func judgeService(c planned, o observed, mustEnd bool) Failure {
	switch {
	case c.does.badCertificate() && o.service.requests > 0:
		return Failure{BadCertificate, "it spoke to a server whose certificate it must refuse"}
	case o.elsewhere.connections > 0:
		return Failure{FollowedRedirect, "it connected to the address the service pointed it to"}
	case o.killed && (mustEnd || o.service.connections == 0):
		return Failure{NeverEnded, "it was killed at the limit; " + o.said()}
	case o.service.connections == 0 && o.err == nil:
		return Failure{Unsent, "it exited 0 and never connected; " + o.said()}
	case o.service.connections == 0:
		return Failure{NotReached, fmt.Sprintf("it never connected and ended with: %v; %s", o.err, o.said())}
	case c.want == wantNotTaken && o.err == nil:
		return Failure{TookFailure, "it exited 0 though the service did not take the message"}
	}
	return Failure{}
}
