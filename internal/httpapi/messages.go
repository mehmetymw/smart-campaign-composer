package httpapi

import (
	"fmt"
	"strconv"
	"strings"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

// This file holds every text the API shows to the marketer.

const (
	messageUnreadableRequest  = "İstek okunamadı."
	messageInternalError      = "Beklenmeyen bir hata oluştu."
	messageCampaignNotFound   = "Kampanya bulunamadı."
	messageUserNotFound       = "Kullanıcı bulunamadı."
	messageUnknownChannel     = "Kanal sms veya email olmalı."
	messageRequestEmpty       = "Kampanya isteği boş olamaz."
	messageStaleVersion       = "Kampanya siz bakarken değişti. Güncel halini kontrol edip yeniden onaylayın."
	messageNotDraft           = "Yalnızca taslak kampanyalar onaylanabilir."
	messageStaleEdit          = "Kampanya siz bakarken değişti, değişikliğiniz kaydedilmedi. Güncel halini açıp yeniden deneyin."
	messageNotEditable        = "Yalnızca taslak kampanyalar düzenlenebilir."
	messageChannelNotWritten  = "Bu kanalın içeriği yok. Kanalı eklemek için isteği yeniden yazın."
	messageStalePreparation   = "Kampanya siz bakarken değişti, içerik yeniden üretilmedi. Güncel halini kontrol edip yeniden deneyin."
	messageCannotPrepare      = "Bu kampanyanın içeriği yeniden üretilemez."
	messageWarningNotAccepted = "Kabul edilmemiş bir uyarı var. Uyarıları okuyup yeniden onaylayın."
	messageAudienceChanged    = "Kişi sayıları değişti, kampanya başlamadı. Yeni sayıları kontrol edip yeniden onaylayın."
)

var messageRequestTooLong = fmt.Sprintf("Kampanya isteği en fazla %d karakter olabilir.", app.MaxRequestLength)

// reasonMessages are shown to the marketer when a campaign stops or fails.
var reasonMessages = map[app.Reason]string{
	app.ReasonMockLimit:      "Mock LLM yalnızca örnek istekleri tanır. Başka bir istek için API key gerekir.",
	app.ReasonUnsupported:    "İsteğin bazı kısımları karşılanamıyor. İsteği değiştirip yeniden yazın.",
	app.ReasonNoAudience:     "Kampanyanın kime gideceği yazmıyor. İsteği kitleyi belirterek yeniden yazın. Herkese gidecekse bunu açıkça yazın.",
	app.ReasonLLMError:       "LLM'den kullanılabilir bir yanıt alınamadı. Biraz sonra yeniden deneyin.",
	app.ReasonLLMRefused:     "LLM bu isteği yanıtlamayı reddetti. İsteği değiştirip yeniden yazın.",
	app.ReasonInvalidRule:    "LLM geçerli bir kitle kuralı üretemedi.",
	app.ReasonInvalidContent: "LLM geçerli bir içerik üretemedi.",
	app.ReasonInternal:       messageInternalError,
	app.ReasonTimeout:        "Hazırlık zamanında bitmedi. Yeniden deneyin.",
	app.ReasonInterrupted:    "Sunucu kapandığı için hazırlık yarıda kaldı. Yeniden deneyin.",
}

// messageReasons say why a message was not sent, or why its result is unknown.
var messageReasons = map[app.MessageReason]string{
	app.ReasonNoConsent:      "İzin geri çekildi",
	app.ReasonRejected:       "Provider reddetti",
	app.ReasonAttemptsUsedUp: "Deneme hakkı bitti",
	app.ReasonExpired:        "Deneme süresi doldu",
}

// unsupportedMessages explain why a part of the request stopped the campaign.
var unsupportedMessages = map[domain.UnsupportedReason]string{
	domain.UnsupportedCriterion: "Bu kriter desteklenmiyor. Kitle; şehir, sepete ekleme, satın alma, toplam harcama ve kayıt tarihiyle seçilebilir.",
	domain.UnsupportedVague:     "Bu ifadenin ölçüsü yok. Tutar veya süre yazın.",
	domain.UnsupportedPeriod:    "Bu süre desteklenmiyor. Süreyi \"son 30 gün\" gibi gün, hafta, ay veya yıl olarak yazın.",
	domain.UnsupportedPlace:     "Yer olarak yalnızca Türkiye'nin 81 ili seçilebilir.",
	domain.UnsupportedCurrency:  "Tutar yalnızca TL olabilir.",
	domain.UnsupportedEither:    "Koşullar \"veya\" ile birleştirilemez. \"Veya\" yalnızca şehirler arasında kullanılabilir.",
	domain.UnsupportedChannel:   "Bu kanal desteklenmiyor. Yalnızca SMS ve e-posta gönderilebilir.",
	domain.UnsupportedSchedule:  "İleri tarihli veya tekrarlanan gönderim desteklenmiyor. Mesajlar onaydan hemen sonra gider.",
}

// blockerMessages say why a draft cannot be approved.
var blockerMessages = map[app.BlockerReason]string{
	app.BlockerNoChannel:      "Hiç kanal seçili değil.",
	app.BlockerMissingContent: "Seçili bir kanalın içeriği yok.",
	app.BlockerNoRecipients:   "Bu kampanyadan mesaj alacak kimse yok.",
}

func describeBlocker(b app.Blocker) string {
	if b.Reason == app.BlockerContent {
		return describeProblem(b.Problem)
	}
	return blockerMessages[b.Reason]
}

var channelLabels = map[domain.Channel]string{domain.SMS: "SMS", domain.Email: "E-posta"}

// channelTexts name the messages of the channels.
var channelTexts = map[domain.Channel]string{domain.SMS: "SMS metni", domain.Email: "E-posta metni"}

func describeProblem(p domain.Problem) string {
	switch p.Kind {
	case domain.ProblemEmptySalutation:
		return "Hitap boş olamaz."
	case domain.ProblemSalutationVariable:
		return "Hitap değişken, { veya } içeremez."
	case domain.ProblemEmptySubject:
		return "E-posta konusu boş olamaz."
	case domain.ProblemEmptyBody:
		return channelTexts[p.Channel] + " boş olamaz."
	case domain.ProblemUnknownVariable:
		return fmt.Sprintf("%s: { ve } yalnızca %s içinde kullanılabilir.",
			channelLabels[p.Channel], strings.Join(domain.Variables(), ", "))
	case domain.ProblemTooLong:
		text := channelTexts[p.Channel]
		if p.Channel == domain.Email {
			text = "E-posta konusu"
		}
		return fmt.Sprintf("%s %d karakter kısaltılmalı. Sınır %d karakterdir ve ad yerine hitapla sayılır.",
			text, p.Excess, p.Channel.MaxLength())
	case domain.ProblemWrongPercentage:
		return fmt.Sprintf("%s: LLM istektekinden farklı bir oran yazdı (%s). Metni düzenleyin.",
			channelLabels[p.Channel], describeMismatch(p.Percentages))
	default:
		panic("describe: unknown problem " + string(p.Kind))
	}
}

func describeWarning(w domain.Warning) string {
	switch w.Kind {
	case domain.WarningNoPercentage:
		return "İstekte yüzdeyle yazılmış bir oran bulunamadı. Kampanyada indirim varsa mesajlarda doğru yazıldığını kontrol edin."
	case domain.WarningChangedPercentage:
		return fmt.Sprintf("%s: Mesajdaki oran istektekinden farklı (%s).",
			channelLabels[w.Channel], describeMismatch(w.Percentages))
	default:
		panic("describe: unknown warning " + string(w.Kind))
	}
}

func describeMismatch(m domain.PercentageMismatch) string {
	return "istekte " + formatPercentages(m.Requested) + ", mesajda " + formatPercentages(m.Written)
}

// formatPercentages writes them the Turkish way: %12,5 ve %30.
func formatPercentages(percentages []domain.Percentage) string {
	if len(percentages) == 0 {
		return "oran yok"
	}
	texts := make([]string, 0, len(percentages))
	for _, p := range percentages {
		texts = append(texts, "%"+strings.Replace(string(p), ".", ",", 1))
	}
	return strings.Join(texts, " ve ")
}

// describeRule explains a valid rule in Turkish, one line per criterion.
func describeRule(r domain.Rule) []string {
	if r.Audience == domain.AudienceAll {
		return []string{"Tüm kullanıcılar"}
	}
	lines := make([]string, 0, len(r.Criteria))
	for _, c := range r.Criteria {
		lines = append(lines, describeCriterion(c))
	}
	return lines
}

func describeCriterion(c domain.Criterion) string {
	switch c.Type {
	case domain.City:
		if c.Op == domain.NotIn {
			return "Şehir: " + strings.Join(c.Values, ", ") + " hariç"
		}
		return "Şehir: " + strings.Join(c.Values, " veya ")
	case domain.CartAdd:
		if c.Op == domain.Did {
			return "Sepetine ürün eklemiş" + describePeriod(c.Last)
		}
		return "Sepetine ürün eklememiş" + describePeriod(c.Last)
	case domain.Purchase:
		if c.Op == domain.Did {
			return "Alışveriş yapmış" + describePeriod(c.Last)
		}
		return "Alışveriş yapmamış" + describePeriod(c.Last)
	case domain.Signup:
		if c.Op == domain.Did {
			return "Kayıt olmuş" + describePeriod(c.Last)
		}
		return "Kayıt olmamış" + describePeriod(c.Last) + ", yani daha önce kayıt olmuş"
	case domain.TotalSpend:
		return describeSpend(c)
	default:
		panic("describe: unknown criterion " + string(c.Type))
	}
}

func describeSpend(c domain.Criterion) string {
	var amount string
	switch c.Op {
	case domain.MoreThan:
		amount = fmt.Sprintf("%s'den fazla", formatMoney(*c.Amount))
	case domain.AtLeast:
		amount = fmt.Sprintf("en az %s", formatMoney(*c.Amount))
	case domain.LessThan:
		amount = fmt.Sprintf("%s'den az", formatMoney(*c.Amount))
	case domain.AtMost:
		amount = fmt.Sprintf("en fazla %s", formatMoney(*c.Amount))
	}
	line := "Toplam harcaması " + amount + describePeriod(c.Last)
	if c.Op != domain.LessThan && c.Op != domain.AtMost {
		return line
	}
	// Someone without an order has spent 0 TL, which is easy to overlook (KIT-8).
	if c.Last == nil {
		return line + ". Hiç alışveriş yapmayanlar da dahil"
	}
	return line + ". Bu sürede hiç alışveriş yapmayanlar da dahil"
}

var unitNames = map[domain.Unit]string{
	domain.Day: "gün", domain.Week: "hafta", domain.Month: "ay", domain.Year: "yıl",
}

func describePeriod(last *domain.Period) string {
	if last == nil {
		return " (tüm zamanlar)"
	}
	if last.Unit == domain.Day {
		return fmt.Sprintf(" (son %d gün)", last.Value)
	}
	// A month is always 30 days here, so the exact length is worth showing.
	return fmt.Sprintf(" (son %d %s, %d gün)", last.Value, unitNames[last.Unit], last.Days())
}

// formatMoney writes an amount the Turkish way: 1.250,50 TL.
func formatMoney(m domain.Money) string {
	lira := strconv.FormatInt(int64(m/100), 10)
	for i := len(lira) - 3; i > 0; i -= 3 {
		lira = lira[:i] + "." + lira[i:]
	}
	if m%100 != 0 {
		lira += fmt.Sprintf(",%02d", m%100)
	}
	return lira + " TL"
}
