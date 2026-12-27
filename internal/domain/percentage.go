package domain

import (
	"regexp"
	"slices"
	"strings"
)

// Percentage is a number without needless zeros and with a decimal point, such as "12.5".
type Percentage string

const percentageSpaces = " \u00a0\u202f\u2009"

var (
	numberAtStart = regexp.MustCompile(`^[0-9]+(?:[.,][0-9]+)?`)
	numberAtEnd   = regexp.MustCompile(`[0-9]+(?:[.,][0-9]+)?$`)
)

// Percentages returns the numbers with a percent sign before or after them, sorted and each one
// once. It looks at no words, so it works in every language.
func Percentages(text string) []Percentage {
	var found []Percentage
	for {
		before, after, ok := strings.Cut(text, "%")
		if !ok {
			break
		}
		spacedBefore := strings.TrimRight(before, percentageSpaces)
		spacedAfter := strings.TrimLeft(after, percentageSpaces)
		// In "2 %30" the sign belongs to 30, so a number right next to it goes first.
		if number := numberAtEnd.FindString(before); number != "" {
			found = append(found, newPercentage(number))
		} else if number := numberAtStart.FindString(after); number != "" {
			found = append(found, newPercentage(number))
			after = after[len(number):]
		} else if number := numberAtEnd.FindString(spacedBefore); number != "" {
			found = append(found, newPercentage(number))
		} else if number := numberAtStart.FindString(spacedAfter); number != "" {
			found = append(found, newPercentage(number))
			after = spacedAfter[len(number):]
		}
		text = after
	}
	slices.Sort(found)
	return slices.Compact(found)
}

func newPercentage(number string) Percentage {
	whole, fraction, _ := strings.Cut(strings.ReplaceAll(number, ",", "."), ".")
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	if fraction = strings.TrimRight(fraction, "0"); fraction != "" {
		whole += "." + fraction
	}
	return Percentage(whole)
}
