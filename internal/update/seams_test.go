package update

import (
	"net/http"
	"testing"
	"time"
)

// swapSeams replaces the given seam fields (nil keeps the current
// value) and restores the prior set on cleanup. see seamSet in update.go.
func swapSeams(t *testing.T, latestURL *string, httpClient, downloadClient *http.Client, now func() time.Time) {
	t.Helper()
	old := seams
	if latestURL != nil {
		seams.latestURL = *latestURL
	}
	if httpClient != nil {
		seams.httpClient = httpClient
	}
	if downloadClient != nil {
		seams.downloadClient = downloadClient
	}
	if now != nil {
		seams.now = now
	}
	t.Cleanup(func() { seams = old })
}
