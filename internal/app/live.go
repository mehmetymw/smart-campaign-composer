package app

import (
	"sync"

	"smart-campaign-composer/internal/domain"
)

// Live holds the content of a campaign while the LLM writes it. It is only in the memory of the
// process that prepares the campaign.
type Live struct {
	mu       sync.Mutex
	content  domain.Content
	finished bool
	changed  chan struct{}
}

func newLive() *Live {
	return &Live{changed: make(chan struct{})}
}

// Read returns everything written so far. changed is closed as soon as that is out of date.
func (l *Live) Read() (content domain.Content, finished bool, changed <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.content, l.finished, l.changed
}

// set replaces the content. The caller must not change it afterwards.
func (l *Live) set(content domain.Content) {
	l.update(func() { l.content = content })
}

func (l *Live) finish() {
	l.update(func() { l.finished = true })
}

func (l *Live) update(change func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	change()
	close(l.changed)
	l.changed = make(chan struct{})
}
