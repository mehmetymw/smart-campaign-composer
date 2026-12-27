// Package llm holds the language models that write rules and content.
package llm

import (
	"context"
	"slices"
	"strings"
	"time"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

// mockPause leaves enough time to watch the mock write.
const mockPause = 150 * time.Millisecond

// Mock works without an API key and only knows its own example requests.
type Mock struct {
	// Pause is the time between two words of the content.
	Pause time.Duration
}

type mockExample struct {
	request string
	// rule is raw JSON, so it goes through the same checks as real LLM output.
	rule string
	// content is empty if the rule stops the campaign.
	content domain.Content
	// invalidContent comes first if it is set, and content is its correction.
	invalidContent domain.Content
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
	{
		request: "Son 3 ayda en az 1.000 TL harcayan kullanıcılara sadece SMS ile %15 indirim duyurusu gönder.",
		rule: `{
			"audience": "filtered",
			"criteria": [
				{"type": "total_spend", "op": "gte", "amount": 1000, "last": {"value": 3, "unit": "month"}}
			],
			"channels": ["sms"],
			"unsupported": []
		}`,
		content: domain.Content{
			Salutation: "Değerli müşterimiz",
			Messages: []domain.Message{
				{
					Channel: domain.SMS,
					Body:    "{{first_name}}, bizi tercih ettiğiniz için teşekkürler! Yeni alışverişinizde %15 indirim sizi bekliyor.",
				},
			},
		},
	},
	{
		request: "Tüm kullanıcılara %10 indirim duyurusu gönder.",
		rule: `{
			"audience": "all",
			"criteria": [],
			"channels": null,
			"unsupported": []
		}`,
		content: domain.Content{
			Salutation: "Değerli müşterimiz",
			Messages: []domain.Message{
				{
					Channel: domain.SMS,
					Body:    "{{first_name}}, tüm ürünlerde %10 indirim başladı. İyi alışverişler!",
				},
				{
					Channel: domain.Email,
					Subject: "%10 indirim başladı",
					Body:    "Merhaba {{first_name}},\n\nTüm ürünlerde %10 indirim başladı.\n\nİyi alışverişler!",
				},
			},
		},
	},
	{
		request: "İstanbul hariç, son 2 haftada kayıt olmuş ve hiç alışveriş yapmamış kullanıcılara %20 hoş geldin indirimi gönder.",
		rule: `{
			"audience": "filtered",
			"criteria": [
				{"type": "city", "op": "not_in", "values": ["İstanbul"]},
				{"type": "signup", "op": "did", "last": {"value": 2, "unit": "week"}},
				{"type": "purchase", "op": "did_not"}
			],
			"channels": null,
			"unsupported": []
		}`,
		content: domain.Content{
			Salutation: "Değerli üyemiz",
			Messages: []domain.Message{
				{
					Channel: domain.SMS,
					Body:    "{{first_name}}, aramıza hoş geldin! İlk alışverişinde %20 indirim seni bekliyor.",
				},
				{
					Channel: domain.Email,
					Subject: "Hoş geldin! İlk alışverişine %20 indirim",
					Body:    "Merhaba {{first_name}},\n\nAramıza katıldığın için teşekkürler. İlk alışverişinde %20 indirim seni bekliyor.\n\nKeyifli alışverişler!",
				},
			},
		},
	},
	{
		request: "Email a 25% discount to customers in Ankara or Izmir who spent less than 500 TL in the last year.",
		rule: `{
			"audience": "filtered",
			"criteria": [
				{"type": "city", "op": "in", "values": ["Ankara", "İzmir"]},
				{"type": "total_spend", "op": "lt", "amount": 500, "last": {"value": 1, "unit": "year"}}
			],
			"channels": ["email"],
			"unsupported": []
		}`,
		content: domain.Content{
			Salutation: "Dear customer",
			Messages: []domain.Message{
				{
					Channel: domain.Email,
					Subject: "Your 25% discount is here",
					Body:    "Hello {{first_name}},\n\nEnjoy a 25% discount on your next order.\n\nHappy shopping!",
				},
			},
		},
	},
	{
		// There is no percentage to compare the messages with, so the draft has a warning (ICR-7).
		request: "Son 6 ayda alışveriş yapmış İzmir'deki kullanıcılara yeni sezon ürünlerinin geldiğini duyur.",
		rule: `{
			"audience": "filtered",
			"criteria": [
				{"type": "city", "op": "in", "values": ["İzmir"]},
				{"type": "purchase", "op": "did", "last": {"value": 6, "unit": "month"}}
			],
			"channels": null,
			"unsupported": []
		}`,
		content: domain.Content{
			Salutation: "Değerli müşterimiz",
			Messages: []domain.Message{
				{
					Channel: domain.SMS,
					Body:    "{{first_name}}, yeni sezon ürünleri geldi! Keşfetmeniz için sizi bekliyoruz.",
				},
				{
					Channel: domain.Email,
					Subject: "Yeni sezon ürünleri geldi",
					Body:    "Merhaba {{first_name}},\n\nYeni sezon ürünleri geldi. Hepsini mağazamızda keşfedebilirsiniz.\n\nKeyifli alışverişler!",
				},
			},
		},
	},
	{
		request: "Ankara'da yaşayan 30 yaşından küçük kullanıcılara %20 indirim gönder.",
		rule: `{
			"audience": "filtered",
			"criteria": [
				{"type": "city", "op": "in", "values": ["Ankara"]}
			],
			"channels": null,
			"unsupported": [
				{"text": "30 yaşından küçük", "reason": "criterion"}
			]
		}`,
	},
	{
		request: "Çok harcayan kullanıcılara %20 indirim gönder.",
		rule: `{
			"audience": "filtered",
			"criteria": [],
			"channels": null,
			"unsupported": [
				{"text": "Çok harcayan", "reason": "vague"}
			]
		}`,
	},
	{
		request: "SMS ile %20 indirim duyurusu gönder.",
		rule: `{
			"audience": "unspecified",
			"criteria": [],
			"channels": ["sms"],
			"unsupported": []
		}`,
	},
	{
		request: "Son 90 günde alışveriş yapmamış Ankara'daki kullanıcılara %15 indirimi sıcak bir dille duyur.",
		rule: `{
			"audience": "filtered",
			"criteria": [
				{"type": "city", "op": "in", "values": ["Ankara"]},
				{"type": "purchase", "op": "did_not", "last": {"value": 90, "unit": "day"}}
			],
			"channels": null,
			"unsupported": []
		}`,
		invalidContent: domain.Content{
			Salutation: "Değerli müşterimiz",
			Messages: []domain.Message{
				{Channel: domain.SMS, Body: "Merhaba {{first_name}}, bir süredir görüşemedik ve sizi gerçekten çok özledik. Yeniden buluşmamızı kutlamak için bütün alışverişlerinizde geçerli %15 indirim hazırladık. Sizi aramızda görmek bizi çok mutlu eder."},
				{Channel: domain.Email, Subject: "Sizi özledik: %15 indirim", Body: "Merhaba {{first_name}},\n\nBir süredir görüşemedik ve sizi özledik.\n\nYeniden buluşmamız için size %15 indirim hazırladık. Sizi tekrar aramızda görmek isteriz."},
			},
		},
		content: domain.Content{
			Salutation: "Değerli müşterimiz",
			Messages: []domain.Message{
				{Channel: domain.SMS, Body: "Merhaba {{first_name}}, sizi özledik! Yeniden buluşmamız için size %15 indirim hazırladık."},
				{Channel: domain.Email, Subject: "Sizi özledik: %15 indirim", Body: "Merhaba {{first_name}},\n\nBir süredir görüşemedik ve sizi özledik.\n\nYeniden buluşmamız için size %15 indirim hazırladık. Sizi tekrar aramızda görmek isteriz."},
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

func (Mock) GenerateRule(_ context.Context, request string, _ *app.Correction) ([]byte, error) {
	example, err := findExample(request)
	return []byte(example.rule), err
}

func (m Mock) GenerateContent(ctx context.Context, request string, _ []domain.Channel,
	correction *app.Correction, show func(domain.Content)) (domain.Content, string, error) {
	example, err := findExample(request)
	if err != nil {
		return domain.Content{}, "", err
	}
	content := example.content
	if correction == nil && len(example.invalidContent.Messages) > 0 {
		content = example.invalidContent
	}
	return content, "", m.write(ctx, content, show)
}

// write shows the content word by word.
func (m Mock) write(ctx context.Context, content domain.Content, show func(domain.Content)) error {
	written := domain.Content{Salutation: content.Salutation}
	for i, message := range content.Messages {
		written.Messages = append(written.Messages, domain.Message{Channel: message.Channel, Subject: message.Subject})
		for word := range strings.SplitAfterSeq(message.Body, " ") {
			written.Messages[i].Body += word
			show(domain.Content{Salutation: written.Salutation, Messages: slices.Clone(written.Messages)})
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(m.Pause):
			}
		}
	}
	return nil
}

func findExample(request string) (mockExample, error) {
	for _, e := range mockExamples {
		if e.request == strings.TrimSpace(request) {
			return e, nil
		}
	}
	return mockExample{}, app.ErrUnknownExample
}
