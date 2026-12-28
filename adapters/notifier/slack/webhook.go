package slack

import (
	"net/http"
	"slices"

	"github.com/guardana/control/adapters/notifier"
)

// host is where Slack takes the posts of an incoming webhook.
const host = "hooks.slack.com"

// ParseTarget reads a webhook's URL as notifier.ParseTarget does, and refuses
// with ErrHost any host but Slack's and a loopback IP address, where a relay
// or a test may listen. No refusal quotes the URL.
func ParseTarget(raw string) (notifier.Target, error) {
	t, err := notifier.ParseTarget(raw)
	if err != nil {
		return notifier.Target{}, err
	}
	if t.Host() != host && !t.Loopback() {
		return notifier.Target{}, ErrHost
	}
	return t, nil
}

// answerTaken is the whole body of the answer that says a message was taken.
const answerTaken = "ok"

// answerErrors are the errors Slack documents for an incoming webhook. No
// other text of an answer is repeated: it is the peer's own.
var answerErrors = []string{
	"invalid_payload", "no_text", "no_service", "no_active_hooks", "no_service_id", "no_team", "team_disabled",
	"invalid_token", "channel_not_found", "user_not_found", "channel_is_archived", "action_prohibited",
	"posting_to_general_channel_denied", "too_many_attachments",
}

// Taken is nil when a says that Slack took the message: status 200 and the
// body "ok", whole. A 200 alone does not: a page that stands between this
// host and Slack answers it too.
func Taken(a notifier.Answer) error {
	said := string(a.Body)
	switch {
	case a.Whole && a.Status == http.StatusOK && said == answerTaken:
		return nil
	case a.Whole && slices.Contains(answerErrors, said):
		return a.NotTaken(said)
	}
	return a.NotTaken("an answer this program does not know")
}
