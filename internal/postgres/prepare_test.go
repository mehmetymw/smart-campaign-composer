package postgres_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/postgres"
	"smart-campaign-composer/internal/postgres/postgrestest"
)

// LLM-7, architecture section 6: a preparation that is over cannot save anything any more.
func TestOldPreparationCannotSave(t *testing.T) {
	store := postgres.NewStore(postgrestest.New(t))
	rule := parse(t, `{"audience": "filtered", "criteria": [{"type": "city", "op": "in", "values": ["İzmir"]}], "channels": null, "unsupported": []}`)
	otherRule := parse(t, `{"audience": "all", "criteria": [], "channels": ["sms"], "unsupported": []}`)
	content := domain.Content{Salutation: "new", Messages: []domain.Message{{Channel: domain.SMS, Body: "new"}}}

	// Every situation starts with a preparation that has its rule, but whose time is over.
	situations := []struct {
		name string
		end  func(*testing.T, app.Campaign)
	}{
		{"it has failed", func(t *testing.T, c app.Campaign) { expire(t, store, 1) }},
		{"it has become a draft", func(t *testing.T, c app.Campaign) {
			if err := store.SaveContent(t.Context(), preparation(c), domain.Content{Salutation: "draft"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"a newer one is running", func(t *testing.T, c app.Campaign) {
			expire(t, store, 1)
			if _, err := store.StartPreparation(t.Context(), c.ID, c.Version, "test", time.Hour); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, situation := range situations {
		t.Run(situation.name, func(t *testing.T) {
			created, err := store.CreateCampaign(t.Context(), "request", "test", -time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			old := preparation(created)
			if err := store.SavePreview(t.Context(), old, rule, calculatedAt); err != nil {
				t.Fatal(err)
			}
			situation.end(t, created)
			before, err := store.Campaign(t.Context(), created.ID)
			if err != nil {
				t.Fatal(err)
			}
			for name, save := range map[string]func() error{
				"preview": func() error { return store.SavePreview(t.Context(), old, otherRule, calculatedAt) },
				"content": func() error { return store.SaveContent(t.Context(), old, content) },
				"failure": func() error {
					return store.EndPreparation(t.Context(), old, app.Stopped, app.ReasonUnsupported, &otherRule)
				},
			} {
				if err := save(); !errors.Is(err, app.ErrPreparationOver) {
					t.Errorf("%s: got error %v, want %v", name, err, app.ErrPreparationOver)
				}
				after, err := store.Campaign(t.Context(), created.ID)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(after, before) {
					t.Errorf("%s: the campaign changed from %+v to %+v", name, before, after)
				}
			}
			if before.Status != app.Preparing {
				return
			}
			// The newer one has its own time limit and can still finish.
			expire(t, store, 0)
			if err := store.SaveContent(t.Context(), preparation(before), content); err != nil {
				t.Errorf("the newer preparation cannot save its content: %v", err)
			}
		})
	}
}

// expire ends the preparations whose time is over and expects so many of them.
func expire(t *testing.T, store *postgres.Store, want int) {
	t.Helper()
	if got, err := store.FailExpiredPreparations(t.Context()); err != nil || got != want {
		t.Fatalf("got %d expired preparations and error %v, want %d", got, err, want)
	}
}

func preparation(c app.Campaign) app.Preparation {
	return app.Preparation{CampaignID: c.ID, Number: c.Preparation}
}
