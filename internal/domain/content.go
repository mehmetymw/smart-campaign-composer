package domain

// Message is the text for one channel. SMS has no subject.
type Message struct {
	Channel Channel
	Subject string
	Body    string
}

// Content is what the LLM writes for a campaign.
type Content struct {
	// Salutation replaces {{first_name}} for users whose name cannot be used.
	Salutation string
	Messages   []Message
}
