package llm_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

const (
	salutationTag = "<salutation>Dear customer</salutation>\n"
	smsTag        = "<sms>Hello</sms>\n"
	subjectTag    = "<email_subject>News</email_subject>\n"
	bodyTag       = "<email_body>Hi there</email_body>\n"
)

var (
	onlySMS   = []domain.Channel{domain.SMS}
	onlyEmail = []domain.Channel{domain.Email}
	both      = []domain.Channel{domain.SMS, domain.Email}
)

func TestContentIsRead(t *testing.T) {
	const (
		sms  = "{{first_name}}, 5 < 10 & <3\nSecond \"line\" 😀"
		body = "Merhaba {{first_name}},\n\n<b>%30</b> </i> > ş\n\n\tHoşça kal"
	)
	smsMessage := domain.Message{Channel: domain.SMS, Body: "Hello"}
	email := domain.Message{Channel: domain.Email, Subject: "News", Body: "Hi there"}
	cases := []struct {
		name     string
		channels []domain.Channel
		answer   string
		want     []domain.Message
	}{
		{"SMS", onlySMS, salutationTag + smsTag, []domain.Message{smsMessage}},
		{"e-mail", onlyEmail, salutationTag + subjectTag + bodyTag, []domain.Message{email}},
		{"both", both, salutationTag + smsTag + subjectTag + bodyTag, []domain.Message{smsMessage, email}},
		{
			"special characters", both,
			salutationTag + "<sms>" + sms + "</sms>" + subjectTag + "<email_body>\n" + body + "\n</email_body>",
			[]domain.Message{
				{Channel: domain.SMS, Body: sms},
				{Channel: domain.Email, Subject: "News", Body: body},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := newFakeAPI(t, message("end_turn", text(c.answer)))
			got, err := api.client("").GenerateContent(t.Context(), "request", c.channels)
			want := domain.Content{Salutation: "Dear customer", Messages: c.want}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v and error %v, want %+v", got, err, want)
			}
		})
	}
}

// Architecture section 6: the tags come exactly once and in order, without other text.
func TestUnreadableContent(t *testing.T) {
	cases := []struct {
		name     string
		channels []domain.Channel
		answer   string
	}{
		{"blank", both, " \n"},
		{"no tags", both, "Hello"},
		{"no salutation", both, smsTag + subjectTag + bodyTag},
		{"no SMS", both, salutationTag + subjectTag + bodyTag},
		{"no subject", both, salutationTag + smsTag + bodyTag},
		{"no e-mail", both, salutationTag + smsTag},
		{"repeated SMS", both, salutationTag + smsTag + smsTag + subjectTag + bodyTag},
		{"repeated last tag", onlySMS, salutationTag + smsTag + smsTag},
		{"SMS opened twice", onlySMS, salutationTag + "<sms>Hello\n" + smsTag},
		{"SMS inside the salutation", onlySMS, "<salutation>Dear " + smsTag + "</salutation>" + smsTag},
		{"unclosed SMS", both, salutationTag + "<sms>Hello\n" + subjectTag + bodyTag},
		{"unclosed last tag", onlySMS, salutationTag + "<sms>Hello"},
		{"wrong order", both, salutationTag + subjectTag + bodyTag + smsTag},
		{"unexpected e-mail", onlySMS, salutationTag + smsTag + subjectTag + bodyTag},
		{"unexpected SMS", onlyEmail, salutationTag + smsTag + subjectTag + bodyTag},
		{"text before", onlySMS, "Here you go:\n" + salutationTag + smsTag},
		{"text between", onlySMS, salutationTag + "and\n" + smsTag},
		{"text after", onlySMS, salutationTag + smsTag + "Good luck!"},
		{"NUL", onlySMS, salutationTag + "<sms>Hel\x00lo</sms>"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := newFakeAPI(t, message("end_turn", text(c.answer)))
			got, err := api.client("").GenerateContent(t.Context(), "request", c.channels)
			if !errors.Is(err, app.ErrContentFormat) {
				t.Errorf("got %+v and error %v, want ErrContentFormat", got, err)
			}
		})
	}
}

// The prompt asks for exactly the tags that are accepted.
func TestPromptDescribesTheContentFormat(t *testing.T) {
	for _, channels := range [][]domain.Channel{onlySMS, onlyEmail, both} {
		api := newFakeAPI(t, message("end_turn", text("")))
		// The answer is unreadable, only the prompt matters here.
		_, _ = api.client("").GenerateContent(t.Context(), "request", channels)
		var tags []string
		for _, block := range api.received()[0].decode(t).System {
			for line := range strings.Lines(block.Text) {
				if strings.HasPrefix(line, "<") {
					tags = append(tags, line)
				}
			}
		}
		answer := strings.Join(tags, "")
		api = newFakeAPI(t, message("end_turn", text(answer)))
		if _, err := api.client("").GenerateContent(t.Context(), "request", channels); err != nil {
			t.Errorf("%v: the format in the prompt is not accepted: %v\n%s", channels, err, answer)
		}
	}
}
