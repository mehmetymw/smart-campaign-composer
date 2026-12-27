package llm

import (
	"errors"
	"fmt"
	"strings"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

// contentTag is one part of the content call's answer: <name>text</name>.
type contentTag struct {
	name        string
	description string
	set         func(*domain.Content, string)
}

// contentTags lists the tags for the channels in the order in which the LLM writes them.
func contentTags(channels []domain.Channel) []contentTag {
	tags := []contentTag{{
		"salutation", "the salutation",
		func(c *domain.Content, text string) { c.Salutation = text },
	}}
	for i, channel := range channels {
		body := func(c *domain.Content, text string) { c.Messages[i].Body = text }
		switch channel {
		case domain.SMS:
			tags = append(tags, contentTag{"sms", "the SMS", body})
		case domain.Email:
			subject := func(c *domain.Content, text string) { c.Messages[i].Subject = text }
			tags = append(tags,
				contentTag{"email_subject", "the subject of the e-mail", subject},
				contentTag{"email_body", "the body of the e-mail", body})
		}
	}
	return tags
}

// contentFormat describes the answer to the LLM.
func contentFormat(channels []domain.Channel) string {
	var b strings.Builder
	for _, tag := range contentTags(channels) {
		fmt.Fprintf(&b, "<%s>%s</%s>\n", tag.name, tag.description, tag.name)
	}
	return b.String()
}

// parseContent accepts exactly the format that contentFormat asks for. Whether the texts
// themselves are valid is not checked here.
func parseContent(answer string, channels []domain.Channel) (domain.Content, error) {
	// PostgreSQL cannot store NUL characters.
	if strings.ContainsRune(answer, 0) {
		return domain.Content{}, fmt.Errorf("%w: NUL character", app.ErrContentFormat)
	}
	content := emptyContent(channels)
	// A tag inside a text would reach the recipients.
	allTags := contentTags(domain.Channels())
	rest := answer
	for _, tag := range contentTags(channels) {
		text, after, err := cutTag(rest, tag.name)
		if err != nil {
			return domain.Content{}, fmt.Errorf("%w: <%s>: %w", app.ErrContentFormat, tag.name, err)
		}
		for _, other := range allTags {
			if strings.Contains(text, "<"+other.name+">") || strings.Contains(text, "</"+other.name+">") {
				return domain.Content{}, fmt.Errorf("%w: <%s> contains the tag %s", app.ErrContentFormat, tag.name, other.name)
			}
		}
		tag.set(&content, text)
		rest = after
	}
	if strings.TrimSpace(rest) != "" {
		return domain.Content{}, fmt.Errorf("%w: text after the last tag", app.ErrContentFormat)
	}
	return content, nil
}

func emptyContent(channels []domain.Channel) domain.Content {
	content := domain.Content{Messages: make([]domain.Message, len(channels))}
	for i, channel := range channels {
		content.Messages[i].Channel = channel
	}
	return content
}

// partialContent reads an answer that is still being written. The tags are left out, also a
// half-written one and one in the wrong place.
func partialContent(answer string, channels []domain.Channel) domain.Content {
	content := emptyContent(channels)
	for _, tag := range contentTags(channels) {
		_, rest, open := strings.Cut(answer, "<"+tag.name+">")
		if !open {
			break
		}
		text := textBeforeTag(rest)
		tag.set(&content, strings.TrimSpace(text))
		_, answer, _ = strings.Cut(rest[len(text):], "</"+tag.name+">")
	}
	return content
}

// textBeforeTag cuts the text off where a tag starts, or where its end may be the start of one.
func textBeforeTag(text string) string {
	for i := range len(text) {
		if text[i] != '<' {
			continue
		}
		for _, tag := range contentTags(domain.Channels()) {
			for _, marker := range []string{"<" + tag.name + ">", "</" + tag.name + ">"} {
				if strings.HasPrefix(text[i:], marker) || strings.HasPrefix(marker, text[i:]) {
					return text[:i]
				}
			}
		}
	}
	return text
}

// cutTag reads the tag at the start of the text and returns what follows it.
func cutTag(text, name string) (inside, after string, err error) {
	text, found := strings.CutPrefix(strings.TrimSpace(text), "<"+name+">")
	if !found {
		return "", "", errors.New("the tag does not come next")
	}
	inside, after, found = strings.Cut(text, "</"+name+">")
	if !found {
		return "", "", errors.New("the tag is not closed")
	}
	return strings.TrimSpace(inside), after, nil
}
