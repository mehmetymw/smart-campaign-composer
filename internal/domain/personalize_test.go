package domain_test

import (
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
