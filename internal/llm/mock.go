// Package llm holds the language models that write rules and content.
package llm

import (
	"context"
	"strings"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

// Mock works without an API key and only knows its own example requests.
type Mock struct{}

type mockExample struct {
	request string
	// rule is raw JSON, so it goes through the same checks as real LLM output.
	rule    string
	content domain.Content
}

var mockExamples = []mockExample{
	{
		request: "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.",
		rule: `{
			"audience": "filtered",
			"criteria": [
				{"type": "city", "op": "in", "values": ["İstanbul"]},
				{"type": "cart_add", "op": "did", "last": {"value": 30, "unit": "day"}},
				{"type": "purchase", "op": "did_not", "last": {"value": 30, "unit": "day"}}
			],
			"channels": null,
			"unsupported": []
		}`,
		content: domain.Content{
			Salutation: "Değerli müşterimiz",
			Messages: []domain.Message{
				{
					Channel: domain.SMS,
					Body:    "{{first_name}}, sepetindeki ürünler seni bekliyor! %30 indirimi kaçırma, alışverişini hemen tamamla.",
				},
				{
					Channel: domain.Email,
					Subject: "Sepetindekilere %30 indirim",
					Body:    "{{first_name}}, merhaba!\n\nSepetine eklediğin ürünler hâlâ seni bekliyor. Şimdi tamamlarsan %30 indirim senin.\n\nKeyifli alışverişler!",
				},
			},
		},
	},
}

func (Mock) Name() string { return "mock" }

func (Mock) Examples() []string {
	requests := make([]string, 0, len(mockExamples))
	for _, e := range mockExamples {
		requests = append(requests, e.request)
	}
	return requests
}

func (Mock) GenerateRule(_ context.Context, request string) ([]byte, error) {
	example, err := findExample(request)
	return []byte(example.rule), err
}

func (Mock) GenerateContent(_ context.Context, request string, _ []domain.Channel) (domain.Content, error) {
	example, err := findExample(request)
	return example.content, err
}

func findExample(request string) (mockExample, error) {
	for _, e := range mockExamples {
		if e.request == strings.TrimSpace(request) {
			return e, nil
		}
	}
	return mockExample{}, app.ErrUnknownExample
}
