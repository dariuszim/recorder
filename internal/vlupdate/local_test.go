package vlupdate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestLocalForkCannotDownloadUpstreamBinary(t *testing.T) {
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer srv.Close()
	if _, err := LatestVersion(context.Background(), srv.URL); err == nil {
		t.Fatal("update lookup enabled")
	}
	if _, err := Download(context.Background(), srv.URL, "1.0.0", t.TempDir(), CLIArtifact()); err == nil {
		t.Fatal("binary download enabled")
	}
	if requests.Load() != 0 {
		t.Fatalf("unexpected upstream requests: %d", requests.Load())
	}
}
