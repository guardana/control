// Package slack turns one notice's message into the JSON of a Slack incoming
// webhook and reads what the webhook answers. The notice's own text goes only
// where Slack reads no markup, and only the one documented answer means that
// Slack took the message.
package slack
