// Package domain holds the campaign rules as pure functions.
package domain

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Rule selects the audience of a campaign. A user has to match every criterion.
type Rule struct {
	Audience AudienceKind `json:"audience"`
	Criteria []Criterion  `json:"criteria"`
	// Channels is nil if the request names none.
	Channels    []Channel     `json:"channels"`
	Unsupported []Unsupported `json:"unsupported"`
}

type AudienceKind string

const (
	AudienceFiltered AudienceKind = "filtered"
	// AudienceAll means the request asks for everyone in so many words.
	AudienceAll AudienceKind = "all"
	// AudienceUnspecified means the request does not say who should get the campaign.
	AudienceUnspecified AudienceKind = "unspecified"
)

// Unsupported is a part of the request that a rule cannot express.
type Unsupported struct {
	Text   string            `json:"text"`
	Reason UnsupportedReason `json:"reason"`
}

type UnsupportedReason string

const (
	// UnsupportedCriterion is a property or an activity the rule does not know.
	UnsupportedCriterion UnsupportedReason = "criterion"
	// UnsupportedVague has no number to compare with, such as "spends a lot".
	UnsupportedVague UnsupportedReason = "vague"
	// UnsupportedPeriod is a calendar date or a unit shorter than a day.
	UnsupportedPeriod UnsupportedReason = "period"
	// UnsupportedPlace is anything but a province: a district, a region or a place abroad.
	UnsupportedPlace    UnsupportedReason = "place"
	UnsupportedCurrency UnsupportedReason = "currency"
	// UnsupportedEither joins criteria with "or".
	UnsupportedEither  UnsupportedReason = "either"
	UnsupportedChannel UnsupportedReason = "channel"
	// UnsupportedSchedule asks for a sending time or for repetition. Campaigns start on approval.
	UnsupportedSchedule UnsupportedReason = "schedule"
)

// UnsupportedReasons returns every reason a rule may give.
func UnsupportedReasons() []UnsupportedReason {
	return []UnsupportedReason{
		UnsupportedCriterion, UnsupportedVague, UnsupportedPeriod, UnsupportedPlace,
		UnsupportedCurrency, UnsupportedEither, UnsupportedChannel, UnsupportedSchedule,
	}
}

type Criterion struct {
	Type CriterionType `json:"type"`
	Op   Operator      `json:"op"`
	// Values holds the cities of a city criterion.
	Values []string `json:"values,omitempty"`
	// Amount is what the total spend is compared with.
	Amount *Money `json:"amount,omitempty"`
	// Last limits a criterion to the most recent period. Nil means all time.
	Last *Period `json:"last,omitempty"`
}

type CriterionType string

const (
	City       CriterionType = "city"
	CartAdd    CriterionType = "cart_add"
	Purchase   CriterionType = "purchase"
	Signup     CriterionType = "signup"
	TotalSpend CriterionType = "total_spend"
)

type Operator string

const (
	In       Operator = "in"
	NotIn    Operator = "not_in"
	Did      Operator = "did"
	DidNot   Operator = "did_not"
	MoreThan Operator = "gt"
	AtLeast  Operator = "gte"
	LessThan Operator = "lt"
	AtMost   Operator = "lte"
)

// operators lists what each criterion type accepts.
var operators = map[CriterionType][]Operator{
	City:       {In, NotIn},
	CartAdd:    {Did, DidNot},
	Purchase:   {Did, DidNot},
	Signup:     {Did, DidNot},
	TotalSpend: {MoreThan, AtLeast, LessThan, AtMost},
}

// Period is a length of time that ends when the audience is calculated.
type Period struct {
	Value int  `json:"value"`
	Unit  Unit `json:"unit"`
}

type Unit string

const (
	Day   Unit = "day"
	Week  Unit = "week"
	Month Unit = "month"
	Year  Unit = "year"
)

var unitDays = map[Unit]int{Day: 1, Week: 7, Month: 30, Year: 365}

// maxPeriodDays keeps date arithmetic in range. It is about 100 years.
const maxPeriodDays = 36500

// Days is the length in days. A month is always 30 days and a year 365.
func (p Period) Days() int {
	return p.Value * unitDays[p.Unit]
}

// Duration returns the period as N times 24 hours.
func (p Period) Duration() time.Duration {
	return time.Duration(p.Days()) * 24 * time.Hour
}

// ParseRule reads and validates a rule written by the LLM. The output is untrusted:
// anything that is not exactly a valid rule is an error. A valid rule may still say that the
// request cannot be fulfilled, see Unsupported and AudienceUnspecified.
func ParseRule(raw []byte) (Rule, error) {
	// Unlike v1, this JSON package refuses repeated names and names in another case. They could
	// hide an unsupported part or turn a filtered audience into everyone.
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Rule{}, fmt.Errorf("rule is not a JSON object: %w", err)
	}
	// A missing field is not the same as an empty one: the LLM may have left something out.
	for _, name := range []string{"audience", "criteria", "channels", "unsupported"} {
		value, ok := fields[name]
		if !ok {
			return Rule{}, fmt.Errorf("field %q is missing", name)
		}
		if name != "channels" && string(value) == "null" {
			return Rule{}, fmt.Errorf("field %q is null", name)
		}
	}
	var rule Rule
	if err := json.Unmarshal(raw, &rule, json.RejectUnknownMembers(true)); err != nil {
		return Rule{}, fmt.Errorf("rule does not match the schema: %w", err)
	}
	if err := rule.validate(); err != nil {
		return Rule{}, err
	}
	return rule, nil
}

func (r Rule) validate() error {
	for i, u := range r.Unsupported {
		if strings.TrimSpace(u.Text) == "" {
			return fmt.Errorf("unsupported part %d has no text", i+1)
		}
		// PostgreSQL cannot store NUL characters.
		if strings.ContainsRune(u.Text, 0) {
			return fmt.Errorf("unsupported part %d contains a NUL character", i+1)
		}
		if !slices.Contains(UnsupportedReasons(), u.Reason) {
			return fmt.Errorf("unsupported part %d: unknown reason %q", i+1, u.Reason)
		}
	}
	switch r.Audience {
	case AudienceFiltered:
		// The only criterion of the request may be an unsupported one.
		if len(r.Criteria) == 0 && len(r.Unsupported) == 0 {
			return errors.New("a filtered audience needs at least one criterion")
		}
	case AudienceAll, AudienceUnspecified:
		if len(r.Criteria) > 0 {
			return fmt.Errorf("audience %q cannot have criteria", r.Audience)
		}
	default:
		return fmt.Errorf("unknown audience %q", r.Audience)
	}
	targetedCities := 0
	for i, c := range r.Criteria {
		if err := c.validate(); err != nil {
			return fmt.Errorf("criterion %d: %w", i+1, err)
		}
		if c.Type == City && c.Op == In {
			targetedCities++
		}
	}
	if targetedCities > 1 {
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
	allowed, known := operators[c.Type]
	if !known {
		return fmt.Errorf("unknown type %q", c.Type)
	}
	if !slices.Contains(allowed, c.Op) {
		return fmt.Errorf("unknown operator %q for %s", c.Op, c.Type)
	}
	if c.Type != City && c.Values != nil {
		return fmt.Errorf("%s has no values", c.Type)
	}
	if c.Type != TotalSpend && c.Amount != nil {
		return fmt.Errorf("%s has no amount", c.Type)
	}
	switch c.Type {
	case City:
		if c.Last != nil {
			return errors.New("a city has no period")
		}
		return validateCities(c.Values)
	case Signup:
		// Everyone has signed up at some time, so without a period this says nothing.
		if c.Last == nil {
			return errors.New("signup needs a period")
		}
	case TotalSpend:
		if c.Amount == nil {
			return errors.New("total_spend needs an amount")
		}
		if *c.Amount == 0 && (c.Op == AtLeast || c.Op == LessThan) {
			return fmt.Errorf("%s 0 TL is the same for every user", c.Op)
		}
	}
	return c.Last.validate()
}

func validateCities(names []string) error {
	if len(names) == 0 {
		return errors.New("the city list is empty")
	}
	for i, city := range names {
		if !slices.Contains(cities, city) {
			return fmt.Errorf("unknown city %q", city)
		}
		if slices.Contains(names[:i], city) {
			return fmt.Errorf("city %q is listed twice", city)
		}
	}
	return nil
}

// validate accepts nil, which means all time.
func (p *Period) validate() error {
	if p == nil {
		return nil
	}
	length, known := unitDays[p.Unit]
	if !known {
		return fmt.Errorf("unknown period unit %q", p.Unit)
	}
	if p.Value < 1 || p.Value > maxPeriodDays/length {
		return fmt.Errorf("period must be between 1 and %d days", maxPeriodDays)
	}
	return nil
}

// SelectedChannels returns the channels to use in display order. A request without a channel
// gets all of them.
func (r Rule) SelectedChannels() []Channel {
	if r.Channels == nil {
		return Channels()
	}
	return slices.DeleteFunc(Channels(), func(c Channel) bool { return !slices.Contains(r.Channels, c) })
}
