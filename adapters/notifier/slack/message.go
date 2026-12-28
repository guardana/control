package slack

import (
	"encoding/json"

	"github.com/guardana/control/adapters/notifier"
)

// maxBodyBytes bounds the JSON of one message.
const maxBodyBytes = 16 << 10

// payload is a message as an incoming webhook takes it. Slack reads Text as
// markup and shows it in notifications, so it holds fixed words, a verdict
// and the notice id alone.
type payload struct {
	Text   string  `json:"text"`
	Blocks []block `json:"blocks"`
}

type block struct {
	Type     string  `json:"type"`
	Text     *plain  `json:"text,omitempty"`
	Fields   []plain `json:"fields,omitempty"`
	Elements []plain `json:"elements,omitempty"`
}

// plain is a text object Slack shows as written.
type plain string

// MarshalJSON writes the one type of text object this package has, so no
// caller can ask for markup.
func (p plain) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{"plain_text", string(p)})
}

// Body is m as the JSON of an incoming webhook: a title, the labelled values,
// the notice id and, for a held call, the closing words. Whatever m holds of
// an outsider's text is in plain_text objects. Over 16384 bytes it is refused
// with ErrTooLarge.
func Body(m notifier.Message) ([]byte, error) {
	text := m.Title + ". "
	if m.Verdict != "" {
		text += m.Verdict + " "
	}
	title, closing := plain(m.Title), plain(m.Closing)
	fields := make([]plain, 0, len(m.Values))
	for _, v := range m.Values {
		fields = append(fields, plain(v.Label+": "+v.Text))
	}
	blocks := []block{
		{Type: "header", Text: &title},
		{Type: "section", Fields: fields},
		{Type: "context", Elements: []plain{plain(m.NoticeID)}},
	}
	if closing != "" {
		blocks = append(blocks, block{Type: "section", Text: &closing})
	}
	body, err := json.Marshal(payload{Text: text + m.NoticeID, Blocks: blocks})
	switch {
	case err != nil:
		return nil, err
	case len(body) > maxBodyBytes:
		return nil, ErrTooLarge
	}
	return body, nil
}
