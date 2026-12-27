package llm_test

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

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
			got, answer, err := api.client("").GenerateContent(t.Context(), "request", c.channels, nil, ignore)
			want := domain.Content{Salutation: "Dear customer", Messages: c.want}
			if err != nil || !reflect.DeepEqual(got, want) || answer != c.answer {
				t.Errorf("got %+v from %q and error %v, want %+v from %q", got, answer, err, want, c.answer)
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
			got, answer, err := api.client("").GenerateContent(t.Context(), "request", c.channels, nil, ignore)
			if !errors.Is(err, app.ErrContentFormat) || answer != c.answer { // the correction needs the answer
				t.Errorf("got %+v from %q and error %v, want ErrContentFormat for %q", got, answer, err, c.answer)
			}
		})
	}
}

// ICR-9, K-042: the text can be shown long before the answer ends, and without the tags.
func TestContentIsShownWhileItIsWritten(t *testing.T) {
	const answer = salutationTag + "<sms>5 < 10 </b> <3</sms>\n" + subjectTag + "<email_body>Hi\n\n<there></email_body>"
	want := domain.Content{Salutation: "Dear customer", Messages: []domain.Message{
		{Channel: domain.SMS, Body: "5 < 10 </b> <3"},
		{Channel: domain.Email, Subject: "News", Body: "Hi\n\n<there>"},
	}}
	// The fake API stops in the middle of the salutation until that has been shown.
	seen, once := make(chan struct{}), sync.Once{}
	api := newFakeAPI(t, func(w http.ResponseWriter, _ *http.Request) {
		events := messageEvents("end_turn", text(answer))
		sendEvents(w, events[:20]...)
		select {
		case <-seen:
		case <-time.After(10 * time.Second):
			t.Error("the beginning is not shown while the answer is being written")
		}
		sendEvents(w, events[20:]...)
	})
	var shown []domain.Content
	_, _, err := api.client("").GenerateContent(t.Context(), "request", both, nil, func(c domain.Content) {
		if c.Salutation != "" {
			once.Do(func() { close(seen) })
		}
		shown = append(shown, c)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range shown {
		// Every text is a beginning of the final one, so no part of a tag is in it.
		if !strings.HasPrefix(want.Salutation, c.Salutation) || len(c.Messages) != 2 ||
			!strings.HasPrefix(want.Messages[0].Body, c.Messages[0].Body) ||
			!strings.HasPrefix(want.Messages[1].Subject, c.Messages[1].Subject) ||
			!strings.HasPrefix(want.Messages[1].Body, c.Messages[1].Body) {
			t.Fatalf("shown %+v, which is not a beginning of %+v", c, want)
		}
	}
	if last := shown[len(shown)-1]; !reflect.DeepEqual(last, want) {
		t.Errorf("shown at the end %+v, want %+v", last, want)
	}
}

// K-042: the tags of an answer that will turn out to be unreadable are not shown either.
func TestTagsOfUnreadableContentAreNotShown(t *testing.T) {
	api := newFakeAPI(t, message("end_turn", text(salutationTag+"<sms>Hello\n"+subjectTag+bodyTag)))
	_, _, _ = api.client("").GenerateContent(t.Context(), "request", both, nil, func(c domain.Content) {
		if strings.Contains(c.Messages[0].Body, "<email_subject>") && !t.Failed() {
			t.Errorf("shown as the SMS: %q", c.Messages[0].Body)
		}
	})
}

// The prompt asks for exactly the tags that are accepted.
func TestPromptDescribesTheContentFormat(t *testing.T) {
	for _, channels := range [][]domain.Channel{onlySMS, onlyEmail, both} {
		api := newFakeAPI(t, message("end_turn", text("")))
		// The answer is unreadable, only the prompt matters here.
		_, _, _ = api.client("").GenerateContent(t.Context(), "request", channels, nil, ignore)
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
		if _, _, err := api.client("").GenerateContent(t.Context(), "request", channels, nil, ignore); err != nil {
			t.Errorf("%v: the format in the prompt is not accepted: %v\n%s", channels, err, answer)
		}
	}
}
