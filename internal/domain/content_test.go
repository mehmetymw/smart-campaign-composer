package domain_test

import (
	"slices"
	"strings"
	"testing"

	"smart-campaign-composer/internal/domain"
)

const salutation = "Değerli müşterimiz" // 18 characters

// finding is a problem or a warning without its details.
type finding struct {
	kind    string
	channel domain.Channel
	excess  int
}

func problems(c domain.Content, request string, channels ...domain.Channel) []finding {
	var found []finding
	for _, p := range c.Problems(request, channels) {
		found = append(found, finding{string(p.Kind), p.Channel, p.Excess})
	}
	return found
}

func warnings(c domain.Content, request string, channels ...domain.Channel) []finding {
	var found []finding
	for _, w := range c.Warnings(request, channels) {
		found = append(found, finding{string(w.Kind), w.Channel, 0})
	}
	return found
}

// ICR-1, ICR-2, ICR-4, ICR-12, K-038. The letter takes two bytes but is one character.
func TestLengthIsMeasuredWithTheSalutation(t *testing.T) {
	letters := func(n int) string { return strings.Repeat("ş", n) }
	sms := func(body string) domain.Message { return domain.Message{Channel: domain.SMS, Body: body} }
	email := func(subject, body string) domain.Message {
		return domain.Message{Channel: domain.Email, Subject: subject, Body: body}
	}
	cases := []struct {
		name       string
		salutation string
		message    domain.Message
		excess     int
	}{
		{"SMS at the limit", salutation, sms(letters(160)), 0},
		{"SMS over the limit", salutation, sms(letters(161)), 1},
		{"subject at the limit", salutation, email(letters(80), "Merhaba"), 0},
		{"subject over the limit", salutation, email(letters(81), "Merhaba"), 1},
		{"the e-mail body has no limit", salutation, email("Merhaba", letters(5000)), 0},
		{"SMS at the limit with the salutation", salutation, sms("{{first_name}}" + letters(142)), 0},
		{"SMS over the limit with the salutation", salutation, sms("{{first_name}}" + letters(143)), 1},
		{"subject at the limit with the salutation", salutation, email("{{first_name}}"+letters(62), "Merhaba"), 0},
		{"subject over the limit with the salutation", salutation, email("{{first_name}}"+letters(63), "Merhaba"), 1},
		{"every place of the variable counts", salutation, sms("{{first_name}}{{first_name}}" + letters(130)), 6},
		{"the template itself may be longer", "Dost", sms("{{first_name}}" + letters(156)), 0},
		{"a long salutation that is not used", letters(200), sms("Merhaba"), 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			content := domain.Content{Salutation: c.salutation, Messages: []domain.Message{c.message}}
			var want []finding
			if c.excess > 0 {
				want = []finding{{string(domain.ProblemTooLong), c.message.Channel, c.excess}}
			}
			if got := problems(content, "Yeni sezonu duyur", c.message.Channel); !slices.Equal(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

// ICR-3, ICR-5, K-014, K-055.
func TestInvalidTexts(t *testing.T) {
	const valid = "Merhaba {{first_name}}"
	problem := func(kind domain.ProblemKind, channel domain.Channel) []finding {
		return []finding{{string(kind), channel, 0}}
	}
	cases := []struct {
		name                           string
		salutation, sms, subject, body string
		want                           []finding
	}{
		{"valid", salutation, valid, valid, valid, nil},
		{"HTML is plain text", "<b>Dost</b>", "<b>Merhaba</b>", "1 < 2 & 3", "<script>", nil},
		{"empty salutation", "", valid, valid, valid, problem(domain.ProblemEmptySalutation, "")},
		{"salutation of spaces", " \n", "Merhaba", "Merhaba", "Merhaba", problem(domain.ProblemEmptySalutation, "")},
		{"variable in the salutation", "Sayın {{first_name}}", valid, valid, valid, problem(domain.ProblemSalutationVariable, "")},
		{"unknown variable in the salutation", "Sayın {{city}}", valid, valid, valid, problem(domain.ProblemSalutationVariable, "")},
		{"opening brace in the salutation", "Sayın {üye", valid, valid, valid, problem(domain.ProblemSalutationVariable, "")},
		{"closing brace in the salutation", "Sayın üye}", valid, valid, valid, problem(domain.ProblemSalutationVariable, "")},
		{"empty SMS", salutation, " ", valid, valid, problem(domain.ProblemEmptyBody, domain.SMS)},
		{"empty subject", salutation, valid, "", valid, problem(domain.ProblemEmptySubject, domain.Email)},
		{"empty e-mail", salutation, valid, valid, "\n", problem(domain.ProblemEmptyBody, domain.Email)},
		{"unknown variable", salutation, "Merhaba {{city}}", valid, valid, problem(domain.ProblemUnknownVariable, domain.SMS)},
		{"unknown variable next to the known one", salutation, valid, valid + " {{last_name}}", valid, problem(domain.ProblemUnknownVariable, domain.Email)},
		{"unknown variable in the e-mail body", salutation, valid, valid, "{{city}}", problem(domain.ProblemUnknownVariable, domain.Email)},
		{"other letters", salutation, "{{First_Name}}", valid, valid, problem(domain.ProblemUnknownVariable, domain.SMS)},
		{"spaces inside", salutation, "{{ first_name }}", valid, valid, problem(domain.ProblemUnknownVariable, domain.SMS)},
		{"not closed", salutation, "{{first_name, merhaba", valid, valid, problem(domain.ProblemUnknownVariable, domain.SMS)},
		{"not opened", salutation, "first_name}}, merhaba", valid, valid, problem(domain.ProblemUnknownVariable, domain.SMS)},
		{"variable inside a variable", salutation, "{{{{first_name}}first_name}}", valid, valid, problem(domain.ProblemUnknownVariable, domain.SMS)},
		{"single braces", salutation, "Merhaba {first_name}", valid, valid, problem(domain.ProblemUnknownVariable, domain.SMS)},
		{"braces around the variable", salutation, "{{{first_name}}}", valid, valid, problem(domain.ProblemUnknownVariable, domain.SMS)},
		{"opening brace in the subject", salutation, valid, valid + " {", valid, problem(domain.ProblemUnknownVariable, domain.Email)},
		{"closing brace in the e-mail body", salutation, valid, valid, valid + " :}", problem(domain.ProblemUnknownVariable, domain.Email)},
		{"each channel has its own", salutation, "{{city}}", "", valid, []finding{
			{string(domain.ProblemUnknownVariable), domain.SMS, 0},
			{string(domain.ProblemEmptySubject), domain.Email, 0},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			content := domain.Content{Salutation: c.salutation, Messages: []domain.Message{
				{Channel: domain.SMS, Body: c.sms},
				{Channel: domain.Email, Subject: c.subject, Body: c.body},
			}}
			if got := problems(content, "Yeni sezonu duyur", domain.SMS, domain.Email); !slices.Equal(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// ICR-6, ICR-7, ICR-8, K-018, K-037: a wrong percentage of the LLM blocks, one of the marketer warns.
func TestPercentageRules(t *testing.T) {
	llm := func(subject, body string) domain.Message {
		return domain.Message{Channel: domain.Email, Subject: subject, Body: body}
	}
	marketer := func(subject, body string) domain.Message {
		return domain.Message{Channel: domain.Email, Subject: subject, Body: body, Edited: true}
	}
	wrong := []finding{{string(domain.ProblemWrongPercentage), domain.Email, 0}}
	changed := []finding{{string(domain.WarningChangedPercentage), domain.Email, 0}}
	none := []finding{{string(domain.WarningNoPercentage), "", 0}}

	cases := []struct {
		name, request string
		message       domain.Message
		problems      []finding
		warnings      []finding
	}{
		{"same", "%30 indirim", llm("%30 indirim", "%30 indirim"), nil, nil},
		{"other spelling", "%12,5 indirim", llm("12.50 % off", "Hello"), nil, nil},
		{"only in the body", "%30 indirim", llm("İndirim", "%30 indirim"), nil, nil},
		{"LLM: another one", "%30 indirim", llm("%50 indirim", "%50 indirim"), wrong, nil},
		{"LLM: missing", "%30 indirim", llm("İndirim", "yüzde 30 indirim"), wrong, nil},
		{"LLM: one too many", "%30 indirim", llm("%30 indirim", "%50 indirim"), wrong, nil},
		{"LLM: both of two", "%50 ve %30", llm("%30 indirim", "%50 indirim"), nil, nil},
		{"LLM: one of two", "%50 ve %30", llm("%30 indirim", "%30 indirim"), wrong, nil},
		{"marketer: same", "%30 indirim", marketer("30% indirim", "Merhaba"), nil, nil},
		{"marketer: another one", "%30 indirim", marketer("%50 indirim", "%50 indirim"), nil, changed},
		{"marketer: missing", "%30 indirim", marketer("İndirim", "Merhaba"), nil, changed},
		{"marketer: one too many", "%30 indirim", marketer("%30 indirim", "%50 indirim"), nil, changed},
		{"none in the request or the text", "yarı fiyatına", llm("Yarı fiyatına", "Merhaba"), nil, none},
		{"none in the request, but in the text", "yarı fiyatına", llm("%50 indirim", "Merhaba"), nil, none},
		{"none in the request, but in the text of the marketer", "yarı fiyatına", marketer("%50 indirim", "Merhaba"), nil, none},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			content := domain.Content{Salutation: salutation, Messages: []domain.Message{c.message}}
			if got := problems(content, c.request, domain.Email); !slices.Equal(got, c.problems) {
				t.Errorf("got problems %+v, want %+v", got, c.problems)
			}
			if got := warnings(content, c.request, domain.Email); !slices.Equal(got, c.warnings) {
				t.Errorf("got warnings %+v, want %+v", got, c.warnings)
			}
		})
	}
}

// ICR-8: the salutation becomes a part of the messages that use the variable, and only of those.
func TestPercentageInTheSalutation(t *testing.T) {
	content := domain.Content{Salutation: "%50 indirimli müşterimiz", Messages: []domain.Message{
		{Channel: domain.SMS, Body: "{{first_name}}, %30 indirim"},
		{Channel: domain.Email, Subject: "%30 indirim", Body: "Merhaba"},
	}}
	want := []finding{{string(domain.WarningChangedPercentage), domain.SMS, 0}}
	if got := warnings(content, "%30 indirim", domain.SMS, domain.Email); !slices.Equal(got, want) {
		t.Errorf("got warnings %+v, want %+v", got, want)
	}
}

// Architecture section 7, K-037: every channel is judged by itself, and only if it is selected.
func TestOnlySelectedChannelsAreChecked(t *testing.T) {
	const request = "%30 indirim"
	content := domain.Content{Salutation: salutation, Messages: []domain.Message{
		{Channel: domain.SMS, Body: "%50 indirim"},
		{Channel: domain.Email, Subject: "%50 indirim", Body: "Merhaba", Edited: true},
	}}
	wrongSMS := []finding{{string(domain.ProblemWrongPercentage), domain.SMS, 0}}
	changedEmail := []finding{{string(domain.WarningChangedPercentage), domain.Email, 0}}
	cases := []struct {
		name               string
		channels           []domain.Channel
		problems, warnings []finding
	}{
		{"both", []domain.Channel{domain.SMS, domain.Email}, wrongSMS, changedEmail},
		{"SMS", []domain.Channel{domain.SMS}, wrongSMS, nil},
		{"e-mail", []domain.Channel{domain.Email}, nil, changedEmail},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := problems(content, request, c.channels...); !slices.Equal(got, c.problems) {
				t.Errorf("got problems %+v, want %+v", got, c.problems)
			}
			if got := warnings(content, request, c.channels...); !slices.Equal(got, c.warnings) {
				t.Errorf("got warnings %+v, want %+v", got, c.warnings)
			}
		})
	}
}
