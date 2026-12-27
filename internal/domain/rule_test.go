package domain_test

import (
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
	const push = `{"text": "push bildirimi", "reason": "channel"}`
	both := []domain.Channel{domain.SMS, domain.Email}
	cases := []struct {
		name, rule string
		channels   []domain.Channel
	}{
		{"example, no channel in the request (KAN-1)", exampleRule, both},
		{"only SMS", withChannels(`["sms"]`), []domain.Channel{domain.SMS}},
		{"only e-mail", withChannels(`["email"]`), []domain.Channel{domain.Email}},
		{"channels come in display order", withChannels(`["email", "sms"]`), both},
		{"several cities in one list", withCriteria(`{"type": "city", "op": "in", "values": ["İstanbul", "Ankara"]}`), both},
		{"no period", withCriteria(`{"type": "purchase", "op": "did_not"}`), both},
		{"same type twice (KIT-3)", withCriteria(
			`{"type": "purchase", "op": "did", "last": {"value": 90, "unit": "day"}}`,
			`{"type": "purchase", "op": "did_not", "last": {"value": 30, "unit": "day"}}`), both},
		{"targeted and excluded cities", withCriteria(
			`{"type": "city", "op": "not_in", "values": ["İstanbul"]}`,
			`{"type": "city", "op": "in", "values": ["Ankara", "İzmir"]}`,
			`{"type": "city", "op": "not_in", "values": ["Bursa", "Muğla"]}`), both},
		{"signup", withCriteria(`{"type": "signup", "op": "did_not", "last": {"value": 1, "unit": "week"}}`), both},
		{"spent more than 0", withCriteria(`{"type": "total_spend", "op": "gt", "amount": 0}`), both},
		{"spent at most 0", withCriteria(`{"type": "total_spend", "op": "lte", "amount": 0}`), both},
		{"longest period in days", withCriteria(purchaseWithin(`{"value": 36500, "unit": "day"}`)), both},
		{"longest period in weeks", withCriteria(purchaseWithin(`{"value": 5214, "unit": "week"}`)), both},
		{"longest period in months", withCriteria(purchaseWithin(`{"value": 1216, "unit": "month"}`)), both},
		{"longest period in years", withCriteria(purchaseWithin(`{"value": 100, "unit": "year"}`)), both},
		{"everyone", withAudience("all", ``, ``), both},

		// The request cannot be fulfilled, but that is no mistake of the LLM.
		{"no audience in the request (KIT-7)", withAudience("unspecified", ``, ``), both},
		{"the only criterion is unsupported (KIT-6)", withAudience("filtered", ``, push), both},
		{"everyone on an unsupported channel (KAN-2)", withAudience("all", ``, push), both},
		{"no audience and an unsupported channel", withAudience("unspecified", ``, push), both},
		{"complete audience, but a sending time (GON-11)", withAudience("filtered",
			`{"type": "city", "op": "in", "values": ["İstanbul"]}`, `{"text": "yarın gönder", "reason": "schedule"}`), both},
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
	const vague = `{"text": "Çok harcayan", "reason": "vague"}`
	within := func(period string) string { return withCriteria(purchaseWithin(period)) }
	spent := func(op, amount string) string {
		return withCriteria(`{"type": "total_spend", "op": "` + op + `", "amount": ` + amount + `}`)
	}
	unsupported := func(parts string) string { return withAudience("filtered", istanbul, parts) }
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
		{"audience is null", strings.Replace(exampleRule, `"filtered"`, `null`, 1)},
		{"criteria is null", `{"audience": "all", "criteria": null, "channels": null, "unsupported": []}`},
		{"unsupported is null", strings.Replace(exampleRule, `"unsupported": []`, `"unsupported": null`, 1)},
		{"everyone, but with a criterion", withAudience("all", istanbul, ``)},
		{"unspecified audience, but with a criterion", withAudience("unspecified", istanbul, ``)},

		// The last one would win silently.
		{"repeated field in the rule, the second one empty", strings.TrimSuffix(withAudience("filtered", istanbul, vague), `}`) + `, "unsupported": []}`},
		{"repeated field in a criterion", withCriteria(`{"type": "purchase", "op": "did", "last": {"value": 30, "unit": "day"}, "last": null}`)},
		{"repeated field in a period", within(`{"value": 30, "value": 90, "unit": "day"}`)},
		{"repeated field in an unsupported part", unsupported(`{"text": "a", "text": "b", "reason": "vague"}`)},
		{"second audience in another case", `{"audience": "filtered", "Audience": "all", "criteria": [], "channels": null, "unsupported": []}`},
		{"other case in a criterion", withCriteria(`{"type": "purchase", "Op": "did"}`)},
		{"other case in a period", within(`{"value": 30, "Unit": "day"}`)},
		{"other case in an unsupported part", unsupported(`{"Text": "a", "reason": "vague"}`)},

		{"second city list", withCriteria(istanbul, `{"type": "city", "op": "in", "values": ["Ankara"]}`)},
		{"repeated city", withCriteria(`{"type": "city", "op": "in", "values": ["Ankara", "Ankara"]}`)},
		{"no city in the list", withCriteria(`{"type": "city", "op": "in", "values": []}`)},
		{"unknown city", withCriteria(`{"type": "city", "op": "in", "values": ["Berlin"]}`)},
		{"district", withCriteria(`{"type": "city", "op": "in", "values": ["Kadıköy"]}`)},
		{"unknown city next to a known one", withCriteria(`{"type": "city", "op": "in", "values": ["İstanbul", "Berlin"]}`)},
		{"city without Turkish letters", withCriteria(`{"type": "city", "op": "in", "values": ["Istanbul"]}`)},
		{"city in lower case", withCriteria(`{"type": "city", "op": "in", "values": ["ankara"]}`)},
		{"city with a space", withCriteria(`{"type": "city", "op": "in", "values": ["Ankara "]}`)},
		{"unknown excluded city", withCriteria(`{"type": "city", "op": "not_in", "values": ["Berlin"]}`)},
		{"no city to exclude", withCriteria(`{"type": "city", "op": "not_in", "values": []}`)},

		{"unknown criterion type", withCriteria(`{"type": "age", "op": "did"}`)},
		{"unknown operator", withCriteria(`{"type": "purchase", "op": "maybe"}`)},
		{"activity operator on city", withCriteria(`{"type": "city", "op": "did", "values": ["İstanbul"]}`)},
		{"city operator on activity", withCriteria(`{"type": "purchase", "op": "in"}`)},
		{"period on city", withCriteria(`{"type": "city", "op": "in", "values": ["İstanbul"], "last": {"value": 30, "unit": "day"}}`)},
		{"cities on activity", withCriteria(`{"type": "purchase", "op": "did", "values": ["İstanbul"]}`)},
		{"amount on activity", withCriteria(`{"type": "purchase", "op": "did", "amount": 100}`)},
		{"comparison on signup", withCriteria(`{"type": "signup", "op": "gt", "last": {"value": 30, "unit": "day"}}`)},
		{"signup without a period", withCriteria(`{"type": "signup", "op": "did"}`)},
		{"activity operator on spend", spent("did", `100`)},
		{"cities on spend", withCriteria(`{"type": "total_spend", "op": "gt", "amount": 100, "values": ["İstanbul"]}`)},

		{"spend without an amount", withCriteria(`{"type": "total_spend", "op": "gt"}`)},
		{"amount is null", spent("gt", `null`)},
		{"amount is text", spent("gt", `"100"`)},
		{"negative amount", spent("gt", `-1`)},
		{"three decimals, maybe a thousand", spent("gt", `100.000`)},
		{"amount with an exponent", spent("gt", `1e3`)},
		{"amount of a billion", spent("gt", `1000000000`)},
		{"at least 0 is everyone", spent("gte", `0`)},
		{"less than 0 is no one", spent("lt", `0.00`)},

		{"zero period", within(`{"value": 0, "unit": "day"}`)},
		{"negative period", within(`{"value": -30, "unit": "day"}`)},
		{"fractional period", within(`{"value": 1.5, "unit": "day"}`)},
		{"period of a million days", within(`{"value": 1000000, "unit": "day"}`)},
		{"period that overflows", within(`{"value": 9223372036854775807, "unit": "day"}`)},
		{"period without unit", within(`{"value": 30}`)},
		{"unknown unit", within(`{"value": 30, "unit": "hour"}`)},
		{"too many days", within(`{"value": 36501, "unit": "day"}`)},
		{"too many weeks", within(`{"value": 5215, "unit": "week"}`)},
		{"too many months", within(`{"value": 1217, "unit": "month"}`)},
		{"too many years", within(`{"value": 101, "unit": "year"}`)},
		{"years that overflow to 144 days", within(`{"value": 50539024859478224, "unit": "year"}`)},

		{"empty channel list", withChannels(`[]`)},
		{"unknown channel", withChannels(`["sms", "push"]`)},
		{"repeated channel", withChannels(`["sms", "sms"]`)},

		{"unsupported part is only text", unsupported(`"30 yaşından küçük"`)},
		{"unsupported part without text", unsupported(`{"reason": "criterion"}`)},
		{"unsupported part with blank text", unsupported(`{"text": " ", "reason": "criterion"}`)},
		{"unsupported part with a NUL character", unsupported(`{"text": "Çok\u0000 harcayan", "reason": "vague"}`)},
		{"unsupported part without a reason", unsupported(`{"text": "30 yaşından küçük"}`)},
		{"unsupported part with an unknown reason", unsupported(`{"text": "30 yaşından küçük", "reason": "age"}`)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if rule, err := domain.ParseRule([]byte(c.rule)); err == nil {
				t.Errorf("accepted as %+v", rule)
			}
		})
	}
}

func TestAmountIsReadInKurus(t *testing.T) {
	for amount, want := range map[string]domain.Money{
		"0": 0, "0.01": 1, "0.5": 50, "100.05": 10005, "1250.50": 125050, "999999999.99": 99999999999,
	} {
		rule, err := domain.ParseRule([]byte(withCriteria(`{"type": "total_spend", "op": "gt", "amount": ` + amount + `}`)))
		if err != nil {
			t.Errorf("%s: %v", amount, err)
		} else if got := *rule.Criteria[0].Amount; got != want {
			t.Errorf("%s TL: got %d kuruş, want %d", amount, got, want)
		}
	}
}

func purchaseWithin(period string) string {
	return `{"type": "purchase", "op": "did", "last": ` + period + `}`
}

func withCriteria(criteria ...string) string {
	return withAudience("filtered", strings.Join(criteria, ","), ``)
}

// withAudience takes the items of the two lists, separated by commas.
func withAudience(audience, criteria, unsupported string) string {
	return `{"audience": "` + audience + `", "criteria": [` + criteria + `], "channels": null, "unsupported": [` + unsupported + `]}`
}

func withChannels(channels string) string {
	return strings.Replace(exampleRule, `"channels": null`, `"channels": `+channels, 1)
}
