package delivery

import (
	"strings"
	"testing"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
)

var tmplContent = content.Content{
	SMSText:      "Merhaba {{first_name}}, %30 indirim!",
	EmailSubject: "{{first_name}}, %30 indirim",
	EmailBody:    "Merhaba {{first_name}},\nBugün %30 indirim var.",
}

func TestBuildMessageSMS(t *testing.T) {
	m, err := BuildMessage(SMS, tmplContent, "+905321234567", "Ayşe", "c1:u2:sms")
	if err != nil {
		t.Fatal(err)
	}
	want := Message{Channel: SMS, To: "+905321234567", Text: "Merhaba Ayşe, %30 indirim!", Key: "c1:u2:sms"}
	if m != want {
		t.Fatalf("message = %+v, want %+v", m, want)
	}
}

func TestBuildMessageEmailHasTextAndHTML(t *testing.T) {
	m, err := BuildMessage(Email, tmplContent, "a@example.com", "Ayşe", "c1:u2:email")
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "Ayşe, %30 indirim" || m.Text != "Merhaba Ayşe,\nBugün %30 indirim var." || m.To != "a@example.com" || m.Key != "c1:u2:email" {
		t.Fatalf("message = %+v", m)
	}
	for _, want := range []string{"<!doctype html>", `<meta charset="utf-8">`, "Merhaba Ayşe,<br>Bugün %30 indirim var."} {
		if !strings.Contains(m.HTML, want) {
			t.Errorf("html misses %q:\n%s", want, m.HTML)
		}
	}
}

// D-05: the body is plain text. The backend escapes it. A hostile name or body must never become markup.
func TestBuildMessageEscapesHTML(t *testing.T) {
	hostile := []string{
		`<script>alert(1)</script>`,
		`"><img src=x onerror=alert(1)>`,
		`</p><a href="javascript:alert(1)">x</a>`,
		`&lt;b&gt; & <b>`,
	}
	for _, name := range hostile {
		c := tmplContent
		c.EmailBody = "Merhaba {{first_name}}\n" + name
		m, err := BuildMessage(Email, c, "a@example.com", name, "k")
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"<script", "<img", "<a ", "<b>"} {
			if strings.Contains(m.HTML, bad) {
				t.Errorf("name %q: html contains %q:\n%s", name, bad, m.HTML)
			}
		}
		if !strings.Contains(m.Text, name) {
			t.Errorf("name %q: the plain-text part must keep the raw text", name)
		}
	}
	m, _ := BuildMessage(Email, content.Content{EmailBody: "a <b> & c\nd"}, "x@example.com", "N", "k")
	if !strings.Contains(m.HTML, "a &lt;b&gt; &amp; c<br>d") {
		t.Fatalf("html = %s", m.HTML)
	}
}

// D-04: an empty first_name uses the fallback in every part.
func TestBuildMessageFallbackName(t *testing.T) {
	for _, name := range []string{"", "   "} {
		sms, _ := BuildMessage(SMS, tmplContent, "+905321234567", name, "k")
		em, _ := BuildMessage(Email, tmplContent, "a@example.com", name, "k")
		for _, got := range []string{sms.Text, em.Subject, em.Text, em.HTML} {
			if !strings.Contains(got, content.FallbackName) {
				t.Errorf("name %q: %q misses the fallback", name, got)
			}
		}
	}
}

func TestBuildMessageUnknownChannel(t *testing.T) {
	if _, err := BuildMessage(Channel("push"), tmplContent, "x", "n", "k"); err == nil {
		t.Fatal("an unknown channel must fail")
	}
}
