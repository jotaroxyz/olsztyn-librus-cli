package update

import (
	"net/http"
	"testing"
	"time"
)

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
