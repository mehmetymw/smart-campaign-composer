package httpapi

import (
	"regexp"
	"strings"
	"testing"

	"smart-campaign-composer/internal/domain"
)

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
		{"excluded cities", `{"type": "city", "op": "not_in", "values": ["İzmir", "Bursa"]}`,
			[]string{"İzmir", "Bursa", "hariç"}, false},
		{"signup, 2 weeks", `{"type": "signup", "op": "did", "last": {"value": 2, "unit": "week"}}`,
			[]string{"kayıt", "2 hafta"}, false},
		{"no signup, 1 year", `{"type": "signup", "op": "did_not", "last": {"value": 1, "unit": "year"}}`,
			[]string{"kayıt", "1 yıl"}, true},
		{"spend, 3 months", `{"type": "total_spend", "op": "gte", "amount": 1000, "last": {"value": 3, "unit": "month"}}`,
			[]string{"harcama", "1.000", "TL", "3 ay"}, false},
		{"spend, all time", `{"type": "total_spend", "op": "gt", "amount": 1250.5}`,
			[]string{"harcama", "1.250,50 TL", "tüm zamanlar"}, false},
	}

	// All criteria are in one rule, so a period leaking into another criterion is noticed.
	var criteria []string
	for _, c := range cases {
		criteria = append(criteria, c.criterion)
	}
	rule, err := domain.ParseRule([]byte(ruleWith(strings.Join(criteria, ","))))
	if err != nil {
		t.Fatal(err)
	}
	lines := describeRule(rule)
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

// KIT-8: someone who never bought anything has spent less than any amount.
func TestDescribeSpendMentionsUsersWithoutOrders(t *testing.T) {
	for _, period := range []string{``, `, "last": {"value": 30, "unit": "day"}`} {
		described := map[string]string{}
		for op, included := range map[string]bool{"gt": false, "gte": false, "lt": true, "lte": true} {
			rule, err := domain.ParseRule([]byte(ruleWith(
				`{"type": "total_spend", "op": "` + op + `", "amount": 100` + period + `}`)))
			if err != nil {
				t.Fatal(err)
			}
			line := strings.Join(describeRule(rule), "\n")
			if got := strings.Contains(line, "alışveriş yapmayan") && strings.Contains(line, "dahil"); got != included {
				t.Errorf("%s: %q: says that users without orders are included: %v, want %v", op, line, got, included)
			}
			if other, repeated := described[line]; repeated {
				t.Errorf("%s and %s are both described as %q", op, other, line)
			}
			described[line] = op
		}
	}
}

func TestDescribeEveryone(t *testing.T) {
	rule, err := domain.ParseRule([]byte(`{"audience": "all", "criteria": [], "channels": null, "unsupported": []}`))
	if err != nil {
		t.Fatal(err)
	}
	if lines := describeRule(rule); len(lines) != 1 || lines[0] == "" {
		t.Errorf("got %q, want one line", lines)
	}
}

func ruleWith(criteria string) string {
	return `{"audience": "filtered", "criteria": [` + criteria + `], "channels": null, "unsupported": []}`
}
