package teams

import (
	"encoding/json"

	"github.com/guardana/control/adapters/notifier"
)

// ErrTooLarge is a message over the size this package sends.
const ErrTooLarge notifier.Refusal = "the message is over 24576 bytes"

// maxBodyBytes keeps a body under the 28 KB the service documents for a
// message. It does not document how it counts them.
const maxBodyBytes = 24 << 10

type message struct {
	Type        string       `json:"type"`
	Attachments []attachment `json:"attachments"`
}

type attachment struct {
	ContentType string `json:"contentType"`
	// ContentURL is always null: the service asks for the member all the same.
	ContentURL *string `json:"contentUrl"`
	Content    card    `json:"content"`
}

type card struct {
	Schema  string `json:"$schema"`
	Type    string `json:"type"`
	Version string `json:"version"`
	Body    []any  `json:"body"`
}

// textBlock is text the card reads as Markdown, so it holds fixed words only.
type textBlock struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	Weight string `json:"weight"`
	Wrap   bool   `json:"wrap"`
}

// richTextBlock is text the card shows as it is written.
type richTextBlock struct {
	Type    string    `json:"type"`
	Inlines []textRun `json:"inlines"`
}

type textRun struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	Weight string `json:"weight,omitempty"`
}

// Body is m as the webhook's request body, or ErrTooLarge. Every text but the
// title stands in a text run.
func Body(m notifier.Message) ([]byte, error) {
	blocks := []any{textBlock{Type: "TextBlock", Text: m.Title, Weight: "Bolder", Wrap: true}}
	for _, v := range m.Values {
		blocks = append(blocks, labelled(v.Label, v.Text))
	}
	blocks = append(blocks, labelled("Notice", m.NoticeID))
	if m.Closing != "" {
		blocks = append(blocks, rich(textRun{Text: m.Closing}))
	}
	body, err := json.Marshal(message{Type: "message", Attachments: []attachment{{
		ContentType: "application/vnd.microsoft.card.adaptive",
		Content: card{
			Schema: "http://adaptivecards.io/schemas/adaptive-card.json", Type: "AdaptiveCard", Version: "1.2", Body: blocks,
		},
	}}})
	switch {
	case err != nil:
		return nil, err
	case len(body) > maxBodyBytes:
		return nil, ErrTooLarge
	}
	return body, nil
}

func labelled(label, text string) richTextBlock {
	return rich(textRun{Text: label + ": ", Weight: "Bolder"}, textRun{Text: text})
}

func rich(runs ...textRun) richTextBlock {
	for i := range runs {
		runs[i].Type = "TextRun"
	}
	return richTextBlock{Type: "RichTextBlock", Inlines: runs}
}

// Taken is nil when a says the workflow accepted the request. The service does
// not document the status of that answer, so any 2xx is one, whatever its body
// holds. None says that the workflow then posted the message.
func Taken(a notifier.Answer) error {
	if a.Status >= 200 && a.Status <= 299 {
		return nil
	}
	return a.NotTaken("")
}
