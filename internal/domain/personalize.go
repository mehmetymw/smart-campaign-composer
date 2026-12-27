package domain

import "strings"

const firstNameVariable = "{{first_name}}"

// Variables returns every variable a message may contain.
func Variables() []string {
	return []string{firstNameVariable}
}

// Personalize fills in the name. A user without a name, or with one that makes the message too
// long, is addressed with the salutation in the whole message.
func (m Message) Personalize(firstName, salutation string) Message {
	if name := strings.TrimSpace(firstName); name != "" {
		if named := m.replaceName(name); named.excess() == 0 {
			return named
		}
	}
	return m.replaceName(salutation)
}

func (m Message) replaceName(name string) Message {
	m.Subject = strings.ReplaceAll(m.Subject, firstNameVariable, name)
	m.Body = strings.ReplaceAll(m.Body, firstNameVariable, name)
	return m
}

// hasUnknownVariable finds every brace outside the variables. A wrongly written variable, such as
// {first_name}, would otherwise reach the recipients as it is.
func hasUnknownVariable(text string) bool {
	for _, variable := range Variables() {
		text = strings.ReplaceAll(text, variable, "")
	}
	return hasBraces(text)
}

func hasBraces(text string) bool {
	return strings.ContainsAny(text, "{}")
}
