package sender

// Message represents an email to send.
type Message struct {
	To          []string          `json:"to"` // required
	Cc          []string          `json:"cc"`
	Bcc         []string          `json:"bcc"`
	Subject     string            `json:"subject"`
	Text        string            `json:"text"` // plain text body (recommended to always set)
	HTML        string            // optional HTML body
	Headers     map[string]string // extra headers
	Attachments []Attachment
}

type Attachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Data        []byte `json:"data"`
}
