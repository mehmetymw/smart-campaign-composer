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
	conditions := make([]string, 0, len(rule.Criteria))
	for _, c := range rule.Criteria {
		condition, err := criterionCondition(q, c, now)
		if err != nil {
			return "", err
		}
		conditions = append(conditions, condition)
	}
	if len(conditions) == 0 {
		// Never fall back to everyone because of a rule that should not have come this far.
		return "", fmt.Errorf("rule without criteria")
	}
	return strings.Join(conditions, " AND "), nil
}

func criterionCondition(q *query, c domain.Criterion, now time.Time) (string, error) {
	if c.Type == domain.City && c.Op == domain.In {
		// An unknown city is NULL, and NULL never matches (KIT-11).
		return "u.city = ANY(" + q.arg(c.Values) + ")", nil
	}
	table, ok := activityTables[c.Type]
	if !ok {
		return "", fmt.Errorf("no SQL for criterion %q %q", c.Type, c.Op)
	}
	activity := "EXISTS (SELECT FROM " + table + " a WHERE a.user_id = u.id AND a.occurred_at <= " + q.arg(now)
	if c.Last != nil {
		activity += " AND a.occurred_at >= " + q.arg(now.Add(-c.Last.Duration()))
	}
	activity += ")"
	switch c.Op {
	case domain.Did:
		return activity, nil
	case domain.DidNot:
		return "NOT " + activity, nil
	default:
		return "", fmt.Errorf("no SQL for criterion %q %q", c.Type, c.Op)
	}
}

// reachable returns the conditions for users u who accept SMS and e-mail,
// limited to the selected channels.
func reachable(q *query, channels []domain.Channel) (sms, email string) {
	sms = "(" + q.arg(slices.Contains(channels, domain.SMS)) + " AND u.sms_consent)"
	email = "(" + q.arg(slices.Contains(channels, domain.Email)) + " AND u.email_consent)"
	return sms, email
}
