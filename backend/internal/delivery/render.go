package delivery

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
)

// emailHTML is the fixed template of the email body (D-05). The body is plain text. html/template escapes
// every line. Nothing from the LLM or from the marketer is markup.
var emailHTML = template.Must(template.New("email").Parse(`<!doctype html>
<html><head><meta charset="utf-8"></head><body>
<p>{{range $i, $line := .Lines}}{{if $i}}<br>{{end}}{{$line}}{{end}}</p>
</body></html>
`))

// BuildMessage renders the stored template for one recipient. An empty first_name uses the fallback of the
// language of the set, c.Lang (D-04, D-15).
// SMS has the text. Email has the subject, the plain-text part and the HTML part.
func BuildMessage(ch Channel, c content.Content, recipient, firstName, key string) (Message, error) {
	switch ch {
	case SMS:
		return Message{Channel: SMS, To: recipient, Text: content.RenderIn(c.SMSText, firstName, c.Lang), Key: key}, nil
	case Email:
		text := content.RenderIn(c.EmailBody, firstName, c.Lang)
		var b strings.Builder
		lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
		if err := emailHTML.Execute(&b, struct{ Lines []string }{lines}); err != nil {
			return Message{}, fmt.Errorf("delivery: render email: %w", err)
		}
		return Message{Channel: Email, To: recipient, Subject: content.RenderIn(c.EmailSubject, firstName, c.Lang),
			Text: text, HTML: b.String(), Key: key}, nil
	}
	return Message{}, unknownChannel(ch)
}
