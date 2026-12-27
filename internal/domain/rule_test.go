package domain_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"smart-campaign-composer/internal/domain"
)

// exampleRule is the rule in architecture section 3.
const exampleRule = `{
	"audience": "filtered",
	"criteria": [
		{"type": "city", "op": "in", "values": ["İstanbul"]},
		{"type": "cart_add", "op": "did", "last": {"value": 30, "unit": "day"}},
		{"type": "purchase", "op": "did_not", "last": {"value": 30, "unit": "day"}}
	],
	"channels": null,
	"unsupported": []
}`

func TestParseRuleAcceptsValidRules(t *testing.T) {
	both := []domain.Channel{domain.SMS, domain.Email}
	cases := []struct {
		name, rule string
		channels   []domain.Channel
	}{
		{"example, no channel in the request (KAN-1)", exampleRule, both},
		{"only SMS", withChannels(`["sms"]`), []domain.Channel{domain.SMS}},
		{"only e-mail", withChannels(`["email"]`), []domain.Channel{domain.Email}},
		{"several cities in one list", withCriteria(`{"type": "city", "op": "in", "values": ["İstanbul", "Ankara"]}`), both},
		{"no period", withCriteria(`{"type": "purchase", "op": "did_not"}`), both},
		{"same type twice (KIT-3)", withCriteria(
			`{"type": "purchase", "op": "did", "last": {"value": 90, "unit": "day"}}`,
			`{"type": "purchase", "op": "did_not", "last": {"value": 30, "unit": "day"}}`), both},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rule, err := domain.ParseRule([]byte(c.rule))
			if err != nil {
				t.Fatal(err)
			}
			if got := rule.SelectedChannels(); !slices.Equal(got, c.channels) {
				t.Errorf("got channels %v, want %v", got, c.channels)
			}
		})
	}
}

// KIT-1, LLM-4: LLM output is untrusted.
func TestParseRuleRejectsInvalidRules(t *testing.T) {
	const istanbul = `{"type": "city", "op": "in", "values": ["İstanbul"]}`
	purchaseWithin := func(period string) string {
		return withCriteria(`{"type": "purchase", "op": "did", "last": ` + period + `}`)
	}
	cases := []struct{ name, rule string }{
		{"empty output", ``},
		{"not JSON", `İstanbul'daki kullanıcılar`},
		{"text after the rule", exampleRule + ` Umarım yardımcı olur.`},
		{"second rule after the rule", exampleRule + exampleRule},
		{"unknown field in the rule", strings.Replace(exampleRule, `"audience"`, `"sql": "SELECT 1", "audience"`, 1)},
		{"unknown field in a criterion", withCriteria(`{"type": "purchase", "op": "did", "sql": "SELECT 1"}`)},
		{"unknown audience", strings.Replace(exampleRule, `"filtered"`, `"some"`, 1)},
		{"no criteria", withCriteria()},
		{"audience field missing", `{"criteria": [{"type": "purchase", "op": "did"}], "channels": null, "unsupported": []}`},
		{"criteria field missing", `{"audience": "filtered", "channels": null, "unsupported": []}`},
		{"channels field missing", `{"audience": "filtered", "criteria": [{"type": "purchase", "op": "did"}], "unsupported": []}`},
		{"unsupported field missing", `{"audience": "filtered", "criteria": [{"type": "purchase", "op": "did"}], "channels": null}`},

		{"second city list", withCriteria(istanbul, `{"type": "city", "op": "in", "values": ["Ankara"]}`)},
		{"repeated city", withCriteria(`{"type": "city", "op": "in", "values": ["Ankara", "Ankara"]}`)},
		{"no city in the list", withCriteria(`{"type": "city", "op": "in", "values": []}`)},
		{"unknown city", withCriteria(`{"type": "city", "op": "in", "values": ["Berlin"]}`)},
		{"district", withCriteria(`{"type": "city", "op": "in", "values": ["Kadıköy"]}`)},
		{"unknown city next to a known one", withCriteria(`{"type": "city", "op": "in", "values": ["İstanbul", "Berlin"]}`)},
		{"city without Turkish letters", withCriteria(`{"type": "city", "op": "in", "values": ["Istanbul"]}`)},
		{"city in lower case", withCriteria(`{"type": "city", "op": "in", "values": ["ankara"]}`)},
		{"city with a space", withCriteria(`{"type": "city", "op": "in", "values": ["Ankara "]}`)},

		{"unknown criterion type", withCriteria(`{"type": "age", "op": "did"}`)},
		{"unknown operator", withCriteria(`{"type": "purchase", "op": "maybe"}`)},
		{"activity operator on city", withCriteria(`{"type": "city", "op": "did", "values": ["İstanbul"]}`)},
		{"city operator on activity", withCriteria(`{"type": "purchase", "op": "in"}`)},
		{"period on city", withCriteria(`{"type": "city", "op": "in", "values": ["İstanbul"], "last": {"value": 30, "unit": "day"}}`)},
		{"cities on activity", withCriteria(`{"type": "purchase", "op": "did", "values": ["İstanbul"]}`)},

		{"zero period", purchaseWithin(`{"value": 0, "unit": "day"}`)},
		{"negative period", purchaseWithin(`{"value": -30, "unit": "day"}`)},
		{"fractional period", purchaseWithin(`{"value": 1.5, "unit": "day"}`)},
		{"period of a million days", purchaseWithin(`{"value": 1000000, "unit": "day"}`)},
		{"period that overflows", purchaseWithin(`{"value": 9223372036854775807, "unit": "day"}`)},
		{"period without unit", purchaseWithin(`{"value": 30}`)},
		{"unknown unit", purchaseWithin(`{"value": 30, "unit": "hour"}`)},

		{"empty channel list", withChannels(`[]`)},
		{"unknown channel", withChannels(`["sms", "push"]`)},
		{"repeated channel", withChannels(`["sms", "sms"]`)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if rule, err := domain.ParseRule([]byte(c.rule)); err == nil {
				t.Errorf("accepted as %+v", rule)
			}
		})
	}
}

// KIT-8. The exact wording is free, so only the facts are checked.
func TestDescribe(t *testing.T) {
	negative := regexp.MustCompile(`m[ae](y[ae]n|m[ıi]ş)`) // yapmayan, eklememiş
	cases := []struct {
		name, criterion string
		want            []string
		negative        bool
	}{
		{"cities", `{"type": "city", "op": "in", "values": ["İstanbul", "Ankara", "Muğla"]}`,
			[]string{"İstanbul", "Ankara", "Muğla"}, false},
		{"cart, 7 days", `{"type": "cart_add", "op": "did", "last": {"value": 7, "unit": "day"}}`,
			[]string{"7 gün", "sepet"}, false},
		{"no cart, 45 days", `{"type": "cart_add", "op": "did_not", "last": {"value": 45, "unit": "day"}}`,
			[]string{"45 gün", "sepet"}, true},
		{"purchase, all time", `{"type": "purchase", "op": "did"}`,
			[]string{"tüm zamanlar"}, false},
		{"no purchase, all time", `{"type": "purchase", "op": "did_not"}`,
			[]string{"tüm zamanlar"}, true},
	}

	// All criteria are in one rule, so a period leaking into another criterion is noticed.
	var criteria []string
	for _, c := range cases {
		criteria = append(criteria, c.criterion)
	}
	rule, err := domain.ParseRule([]byte(withCriteria(criteria...)))
	if err != nil {
		t.Fatal(err)
	}
	lines := rule.Describe()
	if len(lines) != len(cases) {
		t.Fatalf("got %d lines for %d criteria: %q", len(lines), len(cases), lines)
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, want := range c.want {
				if !strings.Contains(strings.ToLower(lines[i]), strings.ToLower(want)) {
					t.Errorf("%q does not contain %q", lines[i], want)
				}
			}
			if negative.MatchString(lines[i]) != c.negative {
				t.Errorf("%q: negative should be %v", lines[i], c.negative)
			}
		})
	}
}

func withCriteria(criteria ...string) string {
	return `{"audience": "filtered", "criteria": [` + strings.Join(criteria, ",") + `], "channels": null, "unsupported": []}`
}

func withChannels(channels string) string {
	return strings.Replace(exampleRule, `"channels": null`, `"channels": `+channels, 1)
}
