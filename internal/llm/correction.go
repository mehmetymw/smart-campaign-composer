package llm

import (
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

const correctionPrompt = "Your answer is not valid. Write the complete answer again in the same format and correct these errors:\n"

// correctionMessages continue the conversation after the first request.
func correctionMessages(c *app.Correction) ([]anthropic.MessageParam, error) {
	if c == nil {
		return nil, nil
	}
	var problems []string
	if c.Err != nil {
		problems = append(problems, c.Err.Error())
	}
	for _, p := range c.Problems {
		problems = append(problems, describeProblem(p))
	}
	// The errors can quote the answer, which is untrusted just like the request.
	list, err := json.Marshal(problems)
	if err != nil {
		return nil, err
	}
	return []anthropic.MessageParam{
		anthropic.NewAssistantMessage(anthropic.NewTextBlock(c.Answer)),
		anthropic.NewUserMessage(anthropic.NewTextBlock(correctionPrompt + string(list))),
	}, nil
}

// describeProblem explains a problem to the LLM. The marketer sees other texts.
func describeProblem(p domain.Problem) string {
	name := "the SMS"
	if p.Channel == domain.Email {
		name = "the e-mail"
	}
	switch p.Kind {
	case domain.ProblemEmptySalutation:
		return "the salutation is empty"
	case domain.ProblemSalutationVariable:
		return "the salutation contains a variable or a curly brace"
	case domain.ProblemEmptySubject:
		return "the subject of the e-mail is empty"
	case domain.ProblemEmptyBody:
		return name + " has no text"
	case domain.ProblemUnknownVariable:
		return fmt.Sprintf("%s contains a curly brace outside %s", name, strings.Join(domain.Variables(), ", "))
	case domain.ProblemTooLong:
		if p.Channel == domain.Email {
			name = "the subject of the e-mail"
		}
		return fmt.Sprintf("%s is %d characters too long: at most %d are allowed, counted with the salutation in place of the variable",
			name, p.Excess, p.Channel.MaxLength())
	case domain.ProblemWrongPercentage:
		return fmt.Sprintf("the percentages in %s are %s, but those in the request are %s",
			name, listPercentages(p.Percentages.Written), listPercentages(p.Percentages.Requested))
	default:
		panic("describe: unknown problem " + string(p.Kind))
	}
}

func listPercentages(percentages []domain.Percentage) string {
	if len(percentages) == 0 {
		return "none"
	}
	texts := make([]string, 0, len(percentages))
	for _, p := range percentages {
		texts = append(texts, string(p)+"%")
	}
	return strings.Join(texts, " and ")
}
