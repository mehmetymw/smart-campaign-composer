// Command mockprovider runs the imitated SMS and e-mail provider.
package main

import (
	"log/slog"
	"net/http"
	"os"
	"time"

	"smart-campaign-composer/internal/mockprovider"
)

const listenAddr = ":9000"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	server := &http.Server{Addr: listenAddr, Handler: mockprovider.NewHandler(), ReadHeaderTimeout: 5 * time.Second}
	slog.Info("mock provider listening", "addr", listenAddr)
	slog.Error("mock provider failed", "error", server.ListenAndServe())
	os.Exit(1)
}
