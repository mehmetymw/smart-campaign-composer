package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/llm"
	"smart-campaign-composer/internal/postgres"
)

var bothChannels = []domain.Channel{domain.SMS, domain.Email}

// ICR-9, K-044, architecture section 10.
func TestContentStream(t *testing.T) {
	gate := make(chan struct{})
	one, two, corrected := texts("%50", "bir"), texts("%50", "bir iki"), texts("%30", "yeni")
	model := &scriptedLLM{rules: []step{{answer: istanbulRule}}, contents: []step{
		{content: two, write: func(ctx context.Context, show func(domain.Content)) error {
			show(one)
			if err := wait(ctx, gate); err != nil {
				return err
			}
			show(two)
			return wait(ctx, gate)
		}},
		{content: corrected, write: func(ctx context.Context, show func(domain.Content)) error {
			if err := wait(ctx, gate); err != nil {
				return err
			}
			show(corrected)
			return wait(ctx, gate)
		}},
	}}
	api := newAPI(t, model)
	var created campaign
	api.create(t, exampleRequest, &created)

	early := api.follow(t, created.ID)
	early.until(t, one)
	late := api.follow(t, created.ID)
	if event, got := late.next(t); event != "content" || !reflect.DeepEqual(got, one) {
		t.Errorf("connected in the middle: got %s %+v first, want everything so far %+v", event, got, one)
	}
	if got := api.read(t, created.ID); got.Status != "preparing" || got.Preview == nil || got.Content != nil || got.CanPrepare {
		t.Errorf("during the preparation: got %+v, want the audience, but no content yet", got)
	}
	api.refuseApproval(t, created.ID, created.Version)

	pass(t, gate)
	early.until(t, two)
	late.until(t, two)
	pass(t, gate)
	early.until(t, domain.Content{}) // the correction has started
	late.until(t, domain.Content{})
	if _, got := api.follow(t, created.ID).next(t); !reflect.DeepEqual(got, domain.Content{}) {
		t.Errorf("connected during the correction: got %+v, want none of the invalid text", got)
	}
	pass(t, gate)
	early.until(t, corrected)
	pass(t, gate)
	early.untilDone(t)
	if got := api.read(t, created.ID); got.Status != "draft" || got.Content == nil {
		t.Errorf("after the end of the stream: got %+v, want the finished draft", got)
	}
	late.untilDone(t)
	if status := api.get(t, "/api/campaigns/"+created.ID+"/stream", nil); status != http.StatusNoContent {
		t.Errorf("nothing is being prepared: got %d, want 204", status)
	}
}

// LLM-5, K-031, K-043: an invalid answer is corrected once, anything else is not.
func TestCorrection(t *testing.T) {
	validRule := step{answer: istanbulRule}
	badRule := step{answer: strings.Replace(istanbulRule, "İstanbul", "Berlin", 1)}
	valid := step{answer: "valid", content: texts("%30", "geçerli")}
	wrong := step{answer: "wrong", content: texts("%50", "ilk")}
	stillWrong := step{answer: "still wrong", content: texts("%40", "ikinci")}
	unreadable := step{answer: "unreadable", err: fmt.Errorf("%w: no tags", app.ErrContentFormat)}
	refused, unavailable := step{err: app.ErrLLMRefused}, step{err: errors.New("LLM is unavailable")}

	cases := []struct {
		name            string
		rules, contents []step
		status          app.Status
		reason          app.Reason
		// content is what the draft has to show.
		content domain.Content
		blocked bool
	}{
		{"valid rule and content", []step{validRule}, []step{valid}, app.Draft, "", valid.content, false},
		{"rule corrected", []step{badRule, validRule}, []step{valid}, app.Draft, "", valid.content, false},
		{"rule invalid twice", []step{badRule, badRule}, nil, app.Failed, app.ReasonInvalidRule, domain.Content{}, false},
		{"rule call fails", []step{unavailable}, nil, app.Failed, app.ReasonLLMError, domain.Content{}, false},
		{"rule refused", []step{refused}, nil, app.Failed, app.ReasonLLMRefused, domain.Content{}, false},
		{"rule refused in the correction", []step{badRule, refused}, nil, app.Failed, app.ReasonLLMRefused, domain.Content{}, false},
		{"content corrected", []step{validRule}, []step{wrong, valid}, app.Draft, "", valid.content, false},
		{"unreadable content corrected", []step{validRule}, []step{unreadable, valid}, app.Draft, "", valid.content, false},
		{"content invalid twice", []step{validRule}, []step{wrong, stillWrong}, app.Draft, "", stillWrong.content, true},
		{"both corrected", []step{badRule, validRule}, []step{wrong, valid}, app.Draft, "", valid.content, false},
		{"content call fails", []step{validRule}, []step{unavailable}, app.Failed, app.ReasonLLMError, domain.Content{}, false},
		{"content refused", []step{validRule}, []step{refused}, app.Failed, app.ReasonLLMRefused, domain.Content{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			model := &scriptedLLM{rules: c.rules, contents: c.contents}
			api := newAPI(t, model)
			api.insertIstanbulUsersWithCart(t)
			got := api.prepare(t, exampleRequest)
			stored, err := api.campaigns.Get(t.Context(), got.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.Status != c.status || stored.Reason != c.reason || (len(got.Blockers) > 0) != c.blocked {
				t.Errorf("got %s because of %q with blockers %q, want %s because of %q, blocked: %v",
					stored.Status, stored.Reason, got.Blockers, c.status, c.reason, c.blocked)
			}
			if c.status == app.Draft && (stored.Content == nil || !reflect.DeepEqual(*stored.Content, c.content)) {
				t.Errorf("got content %+v, want %+v", stored.Content, c.content)
			}
			// The same request would be refused again.
			if want := c.reason != app.ReasonLLMRefused; got.CanPrepare != want {
				t.Errorf("got can_prepare %v, want %v", got.CanPrepare, want)
			}
			checkCorrections(t, "rule", c.rules, model.ruleCorrections)
			checkCorrections(t, "content", c.contents, model.contentCorrections)
		})
	}
}

// checkCorrections requires one call per step, and in the second one what was wrong with the first.
func checkCorrections(t *testing.T, call string, steps []step, got []*app.Correction) {
	t.Helper()
	if len(got) != len(steps) {
		t.Fatalf("got %d %s calls, want %d", len(got), call, len(steps))
	}
	if len(got) > 0 && got[0] != nil {
		t.Errorf("the first %s call has the correction %+v", call, got[0])
	}
	if len(got) < 2 {
		return
	}
	first, correction := steps[0], got[1]
	if correction == nil || correction.Answer != first.answer {
		t.Fatalf("got the %s correction %+v, want the previous answer %q in it", call, correction, first.answer)
	}
	if call == "content" && first.err == nil {
		if want := first.content.Problems(exampleRequest, bothChannels); !reflect.DeepEqual(correction.Problems, want) {
			t.Errorf("got the problems %+v, want %+v", correction.Problems, want)
		}
	} else if correction.Err == nil || first.err != nil && !errors.Is(correction.Err, first.err) {
		t.Errorf("got the error %v in the %s correction, want what was wrong", correction.Err, call)
	}
}

// K-043: even if no answer can be read, the marketer can write the texts.
func TestUnreadableContentBecomesBlockedDraft(t *testing.T) {
	model := &scriptedLLM{rules: []step{{answer: istanbulRule}}, contents: []step{{answer: "?", err: app.ErrContentFormat}}}
	api := newAPI(t, model)
	api.insertIstanbulUsersWithCart(t)
	draft := api.prepare(t, exampleRequest)
	if draft.Status != "draft" || len(draft.Blockers) == 0 || len(model.contentCorrections) != 2 {
		t.Fatalf("got %+v after %d content calls, want a blocked draft after 2", draft, len(model.contentCorrections))
	}
	api.refuseApproval(t, draft.ID, draft.Version)

	written := api.mustEdit(t, draft, change{"salutation": "Sayın üyemiz", "messages": []change{
		{"channel": "sms", "body": "%30 indirim"}, {"channel": "email", "subject": "%30 indirim", "body": "Merhaba"},
	}})
	if status := api.approve(t, draft.ID, written.Version, nil); status != http.StatusOK {
		t.Errorf("approving the texts of the marketer: got %d, want 200", status)
	}
}

// ICR-10, K-035, K-051: writing the content again changes nothing else. That is also true for a
// retry after the content call has failed.
func TestPrepareKeepsTheAudience(t *testing.T) {
	gate := make(chan struct{})
	last := texts("%30", "son")
	model := &scriptedLLM{rules: []step{{answer: istanbulRule}}, contents: []step{
		{content: texts("%30", "ilk")},
		{err: errors.New("LLM is unavailable"), write: func(ctx context.Context, _ func(domain.Content)) error { return wait(ctx, gate) }},
		{content: last},
	}}
	api := newAPI(t, model)
	api.insertIstanbulUsersWithCart(t)
	draft := api.prepare(t, exampleRequest)
	edited := api.mustEdit(t, draft, change{
		"channels": []string{"email"}, "messages": []change{{"channel": "sms", "body": "%30 elle"}},
	})
	if !edited.CanPrepare {
		t.Error("a draft cannot be prepared again")
	}
	// A new calculation of the audience would find nobody.
	api.exec(t, `DELETE FROM cart_events`)

	if status := api.prepareAgain(t, draft.ID, draft.Version, nil); status != http.StatusConflict {
		t.Errorf("stale version: got %d, want 409", status)
	}
	var running campaign
	if status := api.prepareAgain(t, draft.ID, edited.Version, &running); status < 200 || status > 299 {
		t.Fatalf("regenerate: got %d, want 2xx", status)
	}
	running.expectArrays(t)
	if running.Status != "preparing" || running.Version <= edited.Version || running.Content != nil || running.CanPrepare {
		t.Errorf("got %+v, want a newer version that is being prepared, without the old content", running)
	}
	if saved := api.read(t, draft.ID); !reflect.DeepEqual(saved, running) {
		t.Errorf("the answer is %+v, but saved is %+v", running, saved)
	}
	pass(t, gate)
	api.campaigns.Wait()
	failed := api.read(t, draft.ID)
	if failed.Status != "failed" || failed.Message == "" || !failed.CanPrepare || failed.Content != nil {
		t.Errorf("got %+v, want a failure that can be retried", failed)
	}

	if status := api.prepareAgain(t, draft.ID, failed.Version, nil); status < 200 || status > 299 {
		t.Fatalf("retry: got %d, want 2xx", status)
	}
	api.campaigns.Wait()
	finished := api.read(t, draft.ID)
	if finished.Status != "draft" || finished.Message != "" || finished.Version <= failed.Version {
		t.Errorf("got %+v, want a draft with a newer version", finished)
	}
	for name, got := range map[string]campaign{"while regenerating": running, "after the failure": failed, "after the retry": finished} {
		if !reflect.DeepEqual(got.Preview, edited.Preview) {
			t.Errorf("%s: got the preview %+v, want %+v", name, got.Preview, edited.Preview)
		}
	}
	// The channel that is off has a new text too, so it can be turned on again. Nothing counts as
	// edited by the marketer.
	stored, err := api.campaigns.Get(t.Context(), draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Content == nil || !reflect.DeepEqual(*stored.Content, last) {
		t.Errorf("got content %+v, want %+v", stored.Content, last)
	}
	if got := len(model.ruleCorrections); got != 1 {
		t.Errorf("got %d rule calls, want only the first one", got)
	}
}

// K-043: there is no rule to keep.
func TestRetryAfterInvalidRuleAsksForTheRule(t *testing.T) {
	invalid := step{answer: "{}"}
	model := &scriptedLLM{rules: []step{invalid, invalid, {answer: istanbulRule}}, contents: []step{{content: texts("%30", "metin")}}}
	api := newAPI(t, model)
	failed := api.prepare(t, exampleRequest)
	if failed.Status != "failed" {
		t.Fatalf("got status %q, want failed", failed.Status)
	}
	if status := api.prepareAgain(t, failed.ID, failed.Version, nil); status < 200 || status > 299 {
		t.Fatalf("retry: got %d, want 2xx", status)
	}
	api.campaigns.Wait()
	if got := api.read(t, failed.ID); got.Status != "draft" || got.Preview == nil {
		t.Errorf("got %+v, want a draft", got)
	}
	if len(model.ruleCorrections) != 3 || model.ruleCorrections[2] != nil {
		t.Errorf("got rule calls with %+v, want a third one that starts anew", model.ruleCorrections)
	}
}

// Architecture section 5.
func TestOtherCampaignsCannotBePrepared(t *testing.T) {
	api := newAPI(t, llm.Mock{})
	api.insertIstanbulUsersWithCart(t)
	draft := api.prepare(t, exampleRequest)
	for _, c := range []struct {
		status string
		reason any
	}{{"preparing", nil}, {"stopped", "unsupported"}, {"stopped", "mock_limit"}, {"approved", nil}, {"failed", "llm_refused"}} {
		// Everything else is ready, so only the status and the reason can lead to the refusal.
		api.exec(t, `UPDATE campaigns SET status = $1, reason = $2`, c.status, c.reason)
		before := api.read(t, draft.ID)
		var body struct{ Error string }
		if status := api.prepareAgain(t, draft.ID, draft.Version, &body); status != http.StatusConflict || body.Error == "" {
			t.Errorf("%s: got %d with error %q, want 409 with an error", c.status, status, body.Error)
		}
		if after := api.read(t, draft.ID); before.CanPrepare || !reflect.DeepEqual(after, before) {
			t.Errorf("%s: got %+v after %+v, want no change and no offer to prepare", c.status, after, before)
		}
	}
}

// K-035. The first round only opens the database connections, the later ones really overlap.
func TestSimultaneousPrepareStartsOnce(t *testing.T) {
	model := &scriptedLLM{rules: []step{{answer: istanbulRule}}, contents: []step{{content: texts("%30", "metin")}}}
	api := newAPI(t, model)
	draft := api.prepare(t, exampleRequest)
	for round := range 10 {
		var mu sync.Mutex
		var calls sync.WaitGroup
		started := 0
		for range 10 {
			calls.Go(func() {
				_, err := api.campaigns.Prepare(t.Context(), draft.ID, draft.Version)
				if err == nil {
					mu.Lock()
					started++
					mu.Unlock()
				} else if !errors.Is(err, app.ErrStaleVersion) {
					t.Errorf("got error %v, want a stale version", err)
				}
			})
		}
		calls.Wait()
		api.campaigns.Wait()
		if written := len(model.contentCorrections); started != 1 || written != round+2 {
			t.Fatalf("round %d: %d preparations started, %d contents written in total, want 1 and %d", round, started, written, round+2)
		}
		if draft = api.read(t, draft.ID); draft.Status != "draft" {
			t.Fatalf("got status %q, want draft", draft.Status)
		}
	}
}

// LLM-7.
func TestTimeLimit(t *testing.T) {
	cancelled := func(ctx context.Context, _ func(domain.Content)) error { return wait(ctx, nil) }
	rule, content := step{answer: istanbulRule}, step{content: texts("%30", "metin")}
	for name, model := range map[string]*scriptedLLM{
		"rule":    {rules: []step{{write: cancelled}, rule}, contents: []step{content}},
		"content": {rules: []step{rule}, contents: []step{{write: cancelled}, content}},
	} {
		t.Run(name, func(t *testing.T) {
			api := newAPI(t, model)
			api.campaigns.PreparationLimit = time.Second
			failed := api.prepare(t, exampleRequest)
			api.expectReason(t, failed, app.ReasonTimeout)

			api.campaigns.PreparationLimit = time.Minute
			if status := api.prepareAgain(t, failed.ID, failed.Version, nil); status < 200 || status > 299 {
				t.Fatalf("retry: got %d, want 2xx", status)
			}
			api.campaigns.Wait()
			if got := api.read(t, failed.ID); got.Status != "draft" {
				t.Errorf("after the retry: got %+v, want a draft", got)
			}
		})
	}
}

// LLM-7: the API was killed during the preparation, and the next one takes care of it.
func TestLostPreparationIsRecovered(t *testing.T) {
	api := newAPI(t, &scriptedLLM{rules: []step{{answer: istanbulRule}}, contents: []step{{content: texts("%30", "metin")}}})
	store := postgres.NewStore(api.pool)
	running, err := store.CreateCampaign(t.Context(), exampleRequest, "fake", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	lost, err := store.CreateCampaign(t.Context(), exampleRequest, "fake", -time.Second)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	var recovery sync.WaitGroup
	recovery.Go(func() { api.campaigns.RecoverPreparations(ctx) })
	for deadline := time.Now().Add(20 * time.Second); api.read(t, lost.ID).Status == "preparing" && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	recovery.Wait()

	failed := api.read(t, lost.ID)
	api.expectReason(t, failed, app.ReasonTimeout)
	if got := api.read(t, running.ID); got.Status != "preparing" {
		t.Errorf("within its limit: got status %q, want still preparing", got.Status)
	}
	if status := api.prepareAgain(t, lost.ID, failed.Version, nil); status < 200 || status > 299 {
		t.Errorf("retry: got %d, want 2xx", status)
	}
}

// Plan part 8: a shutdown does not leave a campaign in preparation, and whoever follows it learns that.
func TestStopEndsThePreparation(t *testing.T) {
	begun := texts("%30", "yarım")
	api := newAPI(t, &scriptedLLM{rules: []step{{answer: istanbulRule}}, contents: []step{
		{write: func(ctx context.Context, show func(domain.Content)) error {
			show(begun)
			return wait(ctx, nil)
		}},
	}})
	var created campaign
	api.create(t, exampleRequest, &created)
	stream := api.follow(t, created.ID)
	stream.until(t, begun)

	api.campaigns.Stop()
	stream.untilDone(t)
	failed := api.read(t, created.ID)
	api.expectReason(t, failed, app.ReasonInterrupted)

	restarted := app.NewCampaigns(postgres.NewStore(api.pool), &scriptedLLM{contents: []step{{content: texts("%30", "metin")}}}, time.Now)
	if _, err := restarted.Prepare(t.Context(), created.ID, failed.Version); err != nil {
		t.Fatal(err)
	}
	restarted.Wait()
	if got := api.read(t, created.ID); got.Status != "draft" {
		t.Errorf("after the restart: got %+v, want a draft", got)
	}
}

// expectReason requires a failure that is explained and can be retried.
func (a api) expectReason(t *testing.T, failed campaign, reason app.Reason) {
	t.Helper()
	stored, err := a.campaigns.Get(t.Context(), failed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if failed.Status != "failed" || stored.Reason != reason || failed.Message == "" || !failed.CanPrepare {
		t.Fatalf("got %+v because of %q, want a failure because of %q that can be retried", failed, stored.Reason, reason)
	}
}

func (a api) prepareAgain(t *testing.T, id string, version int, body any) int {
	t.Helper()
	response, err := http.Post(a.url+"/api/campaigns/"+id+"/prepare", "application/json",
		strings.NewReader(fmt.Sprintf(`{"version": %d}`, version)))
	return decode(t, response, err, body)
}

// stream reads the server-sent events of a campaign.
type stream struct{ lines *bufio.Scanner }

func (a api) follow(t *testing.T, id string) stream {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url+"/api/campaigns/"+id+"/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	if kind := response.Header.Get("Content-Type"); response.StatusCode != http.StatusOK || !strings.HasPrefix(kind, "text/event-stream") {
		t.Fatalf("stream: got %d with %q, want 200 with server-sent events", response.StatusCode, kind)
	}
	return stream{bufio.NewScanner(response.Body)}
}

// next returns the next event. The event is empty at the end of the stream.
func (s stream) next(t *testing.T) (event string, content domain.Content) {
	t.Helper()
	for s.lines.Scan() {
		name, value, _ := strings.Cut(s.lines.Text(), ": ")
		switch {
		case name == "event":
			event = value
		case name == "data" && event == "content":
			if err := json.Unmarshal([]byte(value), &content); err != nil {
				t.Fatal(err)
			}
			if len(content.Messages) == 0 {
				content.Messages = nil
			}
		case name == "" && value == "" && event != "":
			return event, content
		}
	}
	return "", content
}

// until skips older states, because a slow reader may miss some of them.
func (s stream) until(t *testing.T, want domain.Content) {
	t.Helper()
	for {
		event, got := s.next(t)
		if event != "content" {
			t.Fatalf("the stream ended with %q before it showed %+v", event, want)
		}
		if reflect.DeepEqual(got, want) {
			return
		}
	}
}

// untilDone requires that nothing follows "done".
func (s stream) untilDone(t *testing.T) {
	t.Helper()
	event := "content"
	for event == "content" {
		event, _ = s.next(t)
	}
	if event != "done" {
		t.Fatalf("the stream ended with %q, want done", event)
	}
	if event, _ := s.next(t); event != "" {
		t.Errorf("got %q after done", event)
	}
}

// texts is a content with the same percentage and words on both channels.
func texts(percentage, words string) domain.Content {
	return domain.Content{Salutation: "Değerli müşterimiz", Messages: []domain.Message{
		{Channel: domain.SMS, Body: percentage + " " + words},
		{Channel: domain.Email, Subject: percentage + " indirim", Body: words},
	}}
}

// scriptedLLM answers the calls with one step after the other and repeats the last one. It
// remembers the correction of every call, which is nil if there is none.
type scriptedLLM struct {
	rules, contents                     []step
	mu                                  sync.Mutex
	ruleCorrections, contentCorrections []*app.Correction
}

type step struct {
	answer  string
	content domain.Content
	err     error
	// write runs during the call, unless it is nil.
	write func(ctx context.Context, show func(domain.Content)) error
}

func (*scriptedLLM) Name() string       { return "scripted" }
func (*scriptedLLM) Examples() []string { return nil }

func (s *scriptedLLM) GenerateRule(ctx context.Context, _ string, correction *app.Correction) ([]byte, error) {
	next, err := s.run(ctx, s.rules, &s.ruleCorrections, correction, nil)
	return []byte(next.answer), err
}

func (s *scriptedLLM) GenerateContent(ctx context.Context, _ string, _ []domain.Channel, correction *app.Correction,
	show func(domain.Content)) (domain.Content, string, error) {
	next, err := s.run(ctx, s.contents, &s.contentCorrections, correction, show)
	return next.content, next.answer, err
}

func (s *scriptedLLM) run(ctx context.Context, steps []step, calls *[]*app.Correction, correction *app.Correction,
	show func(domain.Content)) (step, error) {
	s.mu.Lock()
	*calls = append(*calls, correction)
	number := len(*calls)
	s.mu.Unlock()
	if len(steps) == 0 {
		return step{}, errors.New("this call is not in the script")
	}
	next := steps[min(number, len(steps))-1]
	if next.write != nil {
		if err := next.write(ctx, show); err != nil {
			return step{}, err
		}
	}
	return next, next.err
}

// wait blocks the LLM until the test calls pass or the call is cancelled.
func wait(ctx context.Context, gate <-chan struct{}) error {
	select {
	case <-gate:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(30 * time.Second):
		return errors.New("the call was not cancelled")
	}
}

func pass(t *testing.T, gate chan<- struct{}) {
	t.Helper()
	select {
	case gate <- struct{}{}:
	case <-time.After(20 * time.Second):
		t.Fatal("the LLM does not wait at the gate")
	}
}
