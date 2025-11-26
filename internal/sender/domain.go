package sender

// Message represents an email to send.
type Message struct {
	To          []string          `json:"to"` // required
	Cc          []string          `json:"cc"`
	Bcc         []string          `json:"bcc"`
	Subject     string            `json:"subject"`
	Text        string            `json:"text"`    // plain text body (recommended to always set)
	HTML        string            `json:"html"`    // optional HTML body
	Headers     map[string]string `json:"headers"` // extra headers
	Attachments []Attachment      `json:"attachments"`
}

type Attachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Data        []byte `json:"data"`
}
