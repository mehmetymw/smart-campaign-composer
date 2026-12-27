// Package domain holds the campaign rules as pure functions.
package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Rule selects the audience of a campaign. A user has to match every criterion.
type Rule struct {
	Audience    AudienceKind  `json:"audience"`
	Criteria    []Criterion   `json:"criteria"`
	Channels    []Channel     `json:"channels"`
	Unsupported []Unsupported `json:"unsupported"`
}

type AudienceKind string

const AudienceFiltered AudienceKind = "filtered"

// Unsupported is a part of the request that no criterion can express.
type Unsupported struct {
	Text   string `json:"text"`
	Reason string `json:"reason"`
}

type Criterion struct {
	Type CriterionType `json:"type"`
	Op   Operator      `json:"op"`
	// Values holds the cities of a city criterion.
	Values []string `json:"values,omitempty"`
	// Last limits an activity to the most recent period. Nil means all time.
	Last *Period `json:"last,omitempty"`
}

type CriterionType string

const (
	City     CriterionType = "city"
	CartAdd  CriterionType = "cart_add"
	Purchase CriterionType = "purchase"
)

type Operator string

const (
	In     Operator = "in"
	Did    Operator = "did"
	DidNot Operator = "did_not"
)

// Period is a length of time that ends when the audience is calculated.
type Period struct {
	Value int  `json:"value"`
	Unit  Unit `json:"unit"`
}

type Unit string

const Day Unit = "day"

// maxPeriodDays keeps date arithmetic in range. It is about 100 years.
const maxPeriodDays = 36500

// Duration returns the period as N times 24 hours.
func (p Period) Duration() time.Duration {
	return time.Duration(p.Value) * 24 * time.Hour
}

// ParseRule reads and validates a rule written by the LLM. The output is untrusted:
// anything that is not exactly a valid rule is an error.
func ParseRule(raw []byte) (Rule, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Rule{}, fmt.Errorf("rule is not a JSON object: %w", err)
	}
	// A missing field is not the same as an empty one: the LLM may have left something out.
	for _, name := range []string{"audience", "criteria", "channels", "unsupported"} {
		if _, ok := fields[name]; !ok {
			return Rule{}, fmt.Errorf("field %q is missing", name)
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var rule Rule
	if err := decoder.Decode(&rule); err != nil {
		return Rule{}, fmt.Errorf("rule does not match the schema: %w", err)
	}
	if err := rule.validate(); err != nil {
		return Rule{}, err
	}
	return rule, nil
}

func (r Rule) validate() error {
	if r.Audience != AudienceFiltered {
		return fmt.Errorf("audience %q is not supported", r.Audience)
	}
	if len(r.Unsupported) > 0 {
		return errors.New("the request has unsupported parts")
	}
	if len(r.Criteria) == 0 {
		return errors.New("a filtered audience needs at least one criterion")
	}
	cityLists := 0
	for i, c := range r.Criteria {
		if err := c.validate(); err != nil {
			return fmt.Errorf("criterion %d: %w", i+1, err)
		}
		if c.Type == City {
			cityLists++
		}
	}
	if cityLists > 1 {
		return errors.New("targeted cities must be in one list")
	}
	return validateChannels(r.Channels)
}

// validateChannels accepts nil, which means the request names no channel.
func validateChannels(channels []Channel) error {
	if channels != nil && len(channels) == 0 {
		return errors.New("the channel list is empty")
	}
	for i, c := range channels {
		if !c.Valid() {
			return fmt.Errorf("unknown channel %q", c)
		}
		if slices.Contains(channels[:i], c) {
			return fmt.Errorf("channel %q is listed twice", c)
		}
	}
	return nil
}

func (c Criterion) validate() error {
	switch c.Type {
	case City:
		return c.validateCity()
	case CartAdd, Purchase:
		return c.validateActivity()
	default:
		return fmt.Errorf("unknown type %q", c.Type)
	}
}

func (c Criterion) validateCity() error {
	if c.Op != In {
		return fmt.Errorf("unknown operator %q for %s", c.Op, c.Type)
	}
	if c.Last != nil {
		return errors.New("a city has no period")
	}
	if len(c.Values) == 0 {
		return errors.New("the city list is empty")
	}
	for i, city := range c.Values {
		if !slices.Contains(cities, city) {
			return fmt.Errorf("unknown city %q", city)
		}
		if slices.Contains(c.Values[:i], city) {
			return fmt.Errorf("city %q is listed twice", city)
		}
	}
	return nil
}

func (c Criterion) validateActivity() error {
	if c.Op != Did && c.Op != DidNot {
		return fmt.Errorf("unknown operator %q for %s", c.Op, c.Type)
	}
	if c.Values != nil {
		return fmt.Errorf("%s has no values", c.Type)
	}
	if c.Last == nil {
		return nil
	}
	if c.Last.Unit != Day {
		return fmt.Errorf("unknown period unit %q", c.Last.Unit)
	}
	if c.Last.Value < 1 || c.Last.Value > maxPeriodDays {
		return fmt.Errorf("period must be between 1 and %d days", maxPeriodDays)
	}
	return nil
}

// SelectedChannels returns the channels to use. A request without a channel gets all of them.
func (r Rule) SelectedChannels() []Channel {
	if r.Channels == nil {
		return Channels()
	}
	return slices.Clone(r.Channels)
}

// Describe explains a valid rule in Turkish, one line per criterion.
func (r Rule) Describe() []string {
	lines := make([]string, 0, len(r.Criteria))
	for _, c := range r.Criteria {
		lines = append(lines, c.describe())
	}
	return lines
}

func (c Criterion) describe() string {
	switch c.Type {
	case City:
		return "Şehir: " + strings.Join(c.Values, " veya ")
	case CartAdd:
		if c.Op == Did {
			return "Sepetine ürün eklemiş" + c.describePeriod()
		}
		return "Sepetine ürün eklememiş" + c.describePeriod()
	case Purchase:
		if c.Op == Did {
			return "Alışveriş yapmış" + c.describePeriod()
		}
		return "Alışveriş yapmamış" + c.describePeriod()
	default:
		panic("describe: unknown criterion " + string(c.Type))
	}
}

func (c Criterion) describePeriod() string {
	if c.Last == nil {
		return " (tüm zamanlar)"
	}
	return fmt.Sprintf(" (son %d gün)", c.Last.Value)
}
