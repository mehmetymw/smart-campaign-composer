package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"smart-campaign-composer/internal/domain"
)

// ErrChannelNotWritten means there is no content for a channel, because the request does not ask
// for it.
var ErrChannelNotWritten = errors.New("channel has no content")

// Edit is a change by the marketer. Nil fields stay as they are.
type Edit struct {
	Salutation *string
	// Messages replace the messages of their channels.
	Messages []domain.Message
	// Channels are the selected ones. An empty list selects none.
	Channels []domain.Channel
}

// Edit changes a draft if the given version is still the one on record. The new texts are saved
// even if they are not valid, Campaign.Blockers then says what to correct.
func (c *Campaigns) Edit(ctx context.Context, id string, version int, edit Edit) (Campaign, error) {
	return c.store.EditDraft(ctx, id, version, c.now(), edit.apply)
}

// apply returns the changed campaign. It gets a new version only if something is different.
func (e Edit) apply(campaign Campaign) (Campaign, error) {
	content, preview := *campaign.Content, *campaign.Preview
	campaign.Content, campaign.Preview = &content, &preview
	changed := false

	if e.Salutation != nil {
		salutation := cleanText(*e.Salutation)
		changed = salutation != content.Salutation
		content.Salutation = salutation
	}
	content.Messages = slices.Clone(content.Messages)
	for _, m := range e.Messages {
		i := slices.IndexFunc(content.Messages, func(old domain.Message) bool { return old.Channel == m.Channel })
		if i < 0 {
			return Campaign{}, fmt.Errorf("%w: %q", ErrChannelNotWritten, m.Channel)
		}
		old := &content.Messages[i]
		subject, body := cleanText(m.Subject), cleanText(m.Body)
		if m.Channel == domain.SMS {
			subject = ""
		}
		// Saving the text of the LLM again must not turn it into a text of the marketer.
		if subject != old.Subject || body != old.Body {
			old.Subject, old.Body, old.Edited = subject, body, true
			changed = true
		}
	}
	if e.Channels != nil {
		selected := []domain.Channel{}
		for _, channel := range domain.Channels() {
			if slices.Contains(e.Channels, channel) {
				selected = append(selected, channel)
			}
		}
		for _, channel := range e.Channels {
			if _, ok := content.Message(channel); !ok {
				return Campaign{}, fmt.Errorf("%w: %q", ErrChannelNotWritten, channel)
			}
		}
		changed = changed || !slices.Equal(selected, preview.Channels)
		preview.Channels = selected
	}
	if changed {
		campaign.Version++
	}
	return campaign, nil
}
