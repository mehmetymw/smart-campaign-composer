package domain_test

import (
	"testing"

	"smart-campaign-composer/internal/domain"
)

// KIT-2: a city is one of the 81 provinces.
func TestCities(t *testing.T) {
	cities := domain.Cities()
	if len(cities) != 81 {
		t.Errorf("got %d cities, want 81", len(cities))
	}
	seen := map[string]bool{}
	for _, city := range cities {
		if seen[city] {
			t.Errorf("%s is listed twice", city)
		}
		seen[city] = true
	}
}
