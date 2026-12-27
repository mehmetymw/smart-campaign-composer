// Package mockprovider imitates an SMS and e-mail provider. Nothing leaves the machine.
package mockprovider

import (
	"encoding/json"
	"net/http"
)

const maxBodyBytes = 64 << 10

type message struct {
	Channel string `json:"channel"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// NewHandler accepts every complete message.
func NewHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /messages", accept)
	return mux
}

func accept(w http.ResponseWriter, r *http.Request) {
	var m message
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&m); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	complete := m.To != "" && m.Body != "" && (m.Channel == "sms" || m.Channel == "email")
	if !complete || r.Header.Get("Idempotency-Key") == "" {
		http.Error(w, "incomplete message", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
