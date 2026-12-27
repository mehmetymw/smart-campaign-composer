package domain

import "strings"

const firstNameVariable = "{{first_name}}"

// Personalize fills in the name. A user without a usable name is addressed with the salutation.
func (m Message) Personalize(firstName, salutation string) Message {
	name := strings.TrimSpace(firstName)
	if name == "" {
		name = salutation
	}
	m.Subject = strings.ReplaceAll(m.Subject, firstNameVariable, name)
	m.Body = strings.ReplaceAll(m.Body, firstNameVariable, name)
	return m
}
