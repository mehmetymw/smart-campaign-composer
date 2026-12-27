package postgres

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"smart-campaign-composer/internal/domain"
)

// activityTables holds the only table names that can appear in a segment query.
var activityTables = map[domain.CriterionType]string{
	domain.CartAdd:  "cart_events",
	domain.Purchase: "orders",
}

var comparisons = map[domain.Operator]string{
	domain.MoreThan: ">",
	domain.AtLeast:  ">=",
	domain.LessThan: "<",
	domain.AtMost:   "<=",
}

// query collects the parameters of an SQL command while its text is being built.
type query struct {
	args []any
}

// arg adds a parameter and returns its placeholder.
func (q *query) arg(value any) string {
	q.args = append(q.args, value)
	return fmt.Sprintf("$%d", len(q.args))
}

// segmentCondition turns a validated rule into a condition on users u. Values only enter as
// parameters. All periods are measured back from the same now.
func segmentCondition(q *query, rule domain.Rule, now time.Time) (string, error) {
	// Never fall back to everyone because of a rule that should not have come this far.
	if len(rule.Unsupported) > 0 {
		return "", fmt.Errorf("rule with unsupported parts")
	}
	switch {
	case rule.Audience == domain.AudienceAll && len(rule.Criteria) == 0:
		return "true", nil
	case rule.Audience != domain.AudienceFiltered || len(rule.Criteria) == 0:
		return "", fmt.Errorf("audience %q with %d criteria", rule.Audience, len(rule.Criteria))
	}
	conditions := make([]string, 0, len(rule.Criteria))
	for _, c := range rule.Criteria {
		condition, err := criterionCondition(q, c, now)
		if err != nil {
			return "", err
		}
		conditions = append(conditions, condition)
	}
	return strings.Join(conditions, " AND "), nil
}

func criterionCondition(q *query, c domain.Criterion, now time.Time) (string, error) {
	switch c.Type {
	case domain.City:
		return cityCondition(q, c)
	case domain.Signup:
		return didOrNot(c, "("+within(q, "u.signed_up_at", c.Last, now)+")")
	case domain.CartAdd, domain.Purchase:
		return didOrNot(c, "EXISTS (SELECT FROM "+activityTables[c.Type]+
			" a WHERE a.user_id = u.id AND "+within(q, "a.occurred_at", c.Last, now)+")")
	case domain.TotalSpend:
		return spendCondition(q, c, now)
	default:
		return "", noSQL(c)
	}
}

// cityCondition never matches an unknown city, because comparing NULL gives NULL (KIT-11).
func cityCondition(q *query, c domain.Criterion) (string, error) {
	switch c.Op {
	case domain.In:
		return "u.city = ANY(" + q.arg(c.Values) + ")", nil
	case domain.NotIn:
		return "u.city <> ALL(" + q.arg(c.Values) + ")", nil
	default:
		return "", noSQL(c)
	}
}

func didOrNot(c domain.Criterion, condition string) (string, error) {
	switch c.Op {
	case domain.Did:
		return condition, nil
	case domain.DidNot:
		return "NOT " + condition, nil
	default:
		return "", noSQL(c)
	}
}

// spendCondition counts a user without orders as having spent 0.
func spendCondition(q *query, c domain.Criterion, now time.Time) (string, error) {
	comparison, ok := comparisons[c.Op]
	if !ok || c.Amount == nil {
		return "", noSQL(c)
	}
	return "(SELECT coalesce(sum(a.amount_kurus), 0) FROM orders a WHERE a.user_id = u.id AND " +
		within(q, "a.occurred_at", c.Last, now) + ") " + comparison + " " + q.arg(int64(*c.Amount)), nil
}

// within limits a time column to the period that ends now. Both ends count.
func within(q *query, column string, last *domain.Period, now time.Time) string {
	condition := column + " <= " + q.arg(now)
	if last != nil {
		condition += " AND " + column + " >= " + q.arg(now.Add(-last.Duration()))
	}
	return condition
}

func noSQL(c domain.Criterion) error {
	return fmt.Errorf("no SQL for criterion %q %q", c.Type, c.Op)
}

// reachable returns the conditions for users u who accept SMS and e-mail,
// limited to the selected channels.
func reachable(q *query, channels []domain.Channel) (sms, email string) {
	sms = "(" + q.arg(slices.Contains(channels, domain.SMS)) + " AND u.sms_consent)"
	email = "(" + q.arg(slices.Contains(channels, domain.Email)) + " AND u.email_consent)"
	return sms, email
}
