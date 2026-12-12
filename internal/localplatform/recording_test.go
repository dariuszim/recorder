package localplatform

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vodlabs-io/recorder/internal/browsertls"
	"github.com/vodlabs-io/recorder/internal/streamer"
	"github.com/vodlabs-io/recorder/internal/writer/hls"
)

// Exercise the local extractor -> stream state -> real HLS writer path. A
// format's Referer must not discard the extractor's top-level browser UA.
func TestLocalChaturbateRecordsHLS(t *testing.T) {
	const agent = "fixture-browser-agent"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != agent || r.Referer() != "https://chaturbate.com/example/" {
			t.Errorf("recording lost browser headers: %v", r.Header)
			http.Error(w, "missing headers", http.StatusForbidden)
			return
		}
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:2,\nsegment.ts\n#EXT-X-ENDLIST\n")
		} else {
			fmt.Fprint(w, "TSDATA")
		}
	}))
	defer srv.Close()
	raw := fmt.Sprintf(`{"is_live":true,"http_headers":{"user-agent":%q,"Cookie":"secret"},"formats":[{"url":%q,"protocol":"m3u8_native","http_headers":{"Referer":"https://chaturbate.com/example/"}}]}`, agent, srv.URL+"/live.m3u8")
	r := New()
	r.ChaturbateClient = nil
	r.Avatars = noAvatar{}
	r.Run = func(context.Context, ...string) ([]byte, []byte, error) { return []byte(raw), nil, nil }
	state, err := r.Check(context.Background(), streamer.StreamerKey{Platform: "chaturbate", Username: "example"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if state.Status != streamer.StatusLive || len(state.Streams) != 1 || state.Headers["Cookie"] != "" {
		t.Fatalf("unexpected local state: %v", state)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = hls.Record(ctx, hls.Config{URL: state.Streams[0].URL, Headers: state.Headers, OutDir: dir, FileName: "index.m3u8", Retries: 1}, &http.Client{Transport: browsertls.Wrap(nil)}, slog.New(slog.DiscardHandler), make(chan int64, 10))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "000000.ts"))
	if err != nil || string(data) != "TSDATA" {
		t.Fatalf("recorded segment = %q, err=%v", data, err)
	}
}
