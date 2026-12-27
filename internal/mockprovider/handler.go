// Package mockprovider imitates an SMS and e-mail provider. Nothing leaves the machine.
package mockprovider

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"
)

const maxBodyBytes = 64 << 10

// invalidNumber starts the phone numbers that are rejected for good.
const invalidNumber = "+90000"

// Faults are the problems the provider makes on purpose. Rates are between 0 and 1.
type Faults struct {
	// Every answer takes between MinDelay and MaxDelay.
	MinDelay, MaxDelay time.Duration
	// ErrorRate is the share of requests that fail with a 5xx before the message is looked at.
	ErrorRate float64
	// DropRate is the share of the other requests whose connection breaks instead of an answer,
	// after the message has been handled.
	DropRate float64
}

// errorStatuses are equally likely. After a 502 the sender cannot know what happened.
var errorStatuses = []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable}

type message struct {
	Channel string `json:"channel"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

type handler struct {
	store  *Store
	faults Faults
}

func NewHandler(store *Store, faults Faults) http.Handler {
	h := &handler{store: store, faults: faults}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /messages", h.receive)
	return mux
}

func (h *handler) receive(w http.ResponseWriter, r *http.Request) {
	arrivedAt := time.Now()
	key := r.Header.Get("Idempotency-Key")
	var m message
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&m); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if key == "" || m.To == "" || m.Body == "" || (m.Channel != "sms" && m.Channel != "email") {
		http.Error(w, "incomplete message", http.StatusBadRequest)
		return
	}

	// Like a real provider, it goes on when the sender hangs up.
	ctx := context.WithoutCancel(r.Context())
	if err := h.store.addRequest(ctx, key, m.Channel, arrivedAt); err != nil {
		breakConnection("save request", err)
	}
	time.Sleep(h.faults.MinDelay + time.Duration(rand.Float64()*float64(h.faults.MaxDelay-h.faults.MinDelay)))
	if rand.Float64() < h.faults.ErrorRate {
		http.Error(w, "temporary problem", errorStatuses[rand.IntN(len(errorStatuses))])
		return
	}
	accepted, err := h.store.decide(ctx, key, m, !strings.HasPrefix(m.To, invalidNumber))
	if errors.Is(err, errKeyReused) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		breakConnection("save message", err)
	}
	if rand.Float64() < h.faults.DropRate {
		panic(http.ErrAbortHandler)
	}
	if !accepted {
		http.Error(w, "invalid recipient", http.StatusUnprocessableEntity)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// breakConnection ends the request without an answer, because it is not known what was saved.
func breakConnection(action string, err error) {
	slog.Error(action, "error", err)
	panic(http.ErrAbortHandler)
}
