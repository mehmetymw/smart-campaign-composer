package domain_test

import (
	"slices"
	"testing"

	"smart-campaign-composer/internal/domain"
)

// ICR-7, K-024, K-049: the number counts, not how it is written.
func TestPercentages(t *testing.T) {
	cases := []struct {
		name, text string
		want       []domain.Percentage
	}{
		{"sign in front", "%30 indirim", []domain.Percentage{"30"}},
		{"sign behind", "a 30% discount", []domain.Percentage{"30"}},
		{"space", "30 % Rabatt", []domain.Percentage{"30"}},
		{"space after the sign", "% 30 indirim", []domain.Percentage{"30"}},
		{"no-break space", "30\u00a0% de remise", []domain.Percentage{"30"}},
		{"narrow no-break space", "30\u202f% de remise", []domain.Percentage{"30"}},
		{"decimal comma", "%12,5", []domain.Percentage{"12.5"}},
		{"decimal point", "12.5%", []domain.Percentage{"12.5"}},
		{"needless zeros", "%12,50, %030 ve %40,0", []domain.Percentage{"12.5", "30", "40"}},
		{"less than one", "%0,5", []domain.Percentage{"0.5"}},
		{"suffix", "%30'luk", []domain.Percentage{"30"}},
		{"end of a sentence", "İndirim %30. Son 2 gün, %40, 5 ürün.", []domain.Percentage{"30", "40"}},

		{"same number twice", "%30, yani 30 %", []domain.Percentage{"30"}},
		{"several", "%30 ve %50", []domain.Percentage{"30", "50"}},
		{"several with the sign behind", "30% 50%", []domain.Percentage{"30", "50"}},
		{"several with spaces", "30 % 50 %", []domain.Percentage{"30", "50"}},
		{"range", "%30-%50", []domain.Percentage{"30", "50"}},
		{"both spellings in a row", "%30 50%", []domain.Percentage{"30", "50"}},
		{"sign on both sides", "%30%", []domain.Percentage{"30"}},
		{"another number in front", "2 %30 kupon", []domain.Percentage{"30"}},
		{"another number behind", "30% 2 gün", []domain.Percentage{"30"}},

		{"words", "yüzde 30, yarı fiyatına", nil},
		{"numbers without a sign", "50 TL indirim, son 30 gün", nil},
		{"sign without a number", "% indirim %", nil},
		{"no text", "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := domain.Percentages(c.text); !slices.Equal(got, c.want) {
				t.Errorf("%q: got %q, want %q", c.text, got, c.want)
			}
		})
	}
}
