package domain_test

import (
	"strings"
	"testing"

	"smart-campaign-composer/internal/domain"
)

// ICR-3, ICR-5.
func TestPersonalize(t *testing.T) {
	const template = "Merhaba {{first_name}}, {{first_name}}!"
	cases := []struct{ name, template, firstName, want string }{
		{"name", template, "Ayşe", "Merhaba Ayşe, Ayşe!"},
		{"no name", template, "", "Merhaba Değerli müşterimiz, Değerli müşterimiz!"},
		{"name of spaces", template, " \t ", "Merhaba Değerli müşterimiz, Değerli müşterimiz!"},
		{"name that looks like the variable", template, "{{first_name}}", "Merhaba {{first_name}}, {{first_name}}!"},
		{"name with HTML stays plain text", template, "<b>Ali</b>", "Merhaba <b>Ali</b>, <b>Ali</b>!"},
		{"text without the variable", "Merhaba!", "Ayşe", "Merhaba!"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			message := domain.Message{Channel: domain.Email, Subject: c.template, Body: c.template}
			want := domain.Message{Channel: domain.Email, Subject: c.want, Body: c.want}
			if got := message.Personalize(c.firstName, "Değerli müşterimiz"); got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

// ICR-2, ICR-4, K-038: a name that does not fit is replaced in the subject and in the body.
func TestPersonalizeKeepsTheLimit(t *testing.T) {
	letters := func(n int) string { return strings.Repeat("ş", n) }
	cases := []struct {
		name          string
		channel       domain.Channel
		subject, body string
		firstName     string
		want          string // what the variable becomes
	}{
		{"SMS at the limit", domain.SMS, "", "{{first_name}}" + letters(100), letters(60), letters(60)},
		{"SMS over the limit", domain.SMS, "", "{{first_name}}" + letters(100), letters(61), salutation},
		{"every place of the variable counts", domain.SMS, "", "{{first_name}} {{first_name}}" + letters(99), letters(31), salutation},
		{"spaces around the name do not count", domain.SMS, "", "{{first_name}}" + letters(100), " " + letters(60) + " ", letters(60)},
		{"subject at the limit", domain.Email, "{{first_name}}" + letters(50), "Merhaba {{first_name}}", letters(30), letters(30)},
		{"subject over the limit", domain.Email, "{{first_name}}" + letters(50), "Merhaba {{first_name}}", letters(31), salutation},
		{"the e-mail body has no limit", domain.Email, letters(80), "Merhaba {{first_name}}", letters(200), letters(200)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			message := domain.Message{Channel: c.channel, Subject: c.subject, Body: c.body}
			want := domain.Message{
				Channel: c.channel,
				Subject: strings.ReplaceAll(c.subject, "{{first_name}}", c.want),
				Body:    strings.ReplaceAll(c.body, "{{first_name}}", c.want),
			}
			if got := message.Personalize(c.firstName, salutation); got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}
