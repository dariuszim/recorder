package localplatform

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vodlabs-io/recorder/internal/streamer"
)

type avatarTransport func(*http.Request) (*http.Response, error)

func (f avatarTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func avatarPNG() []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 320, 240)))
	return b.Bytes()
}

func TestAvatarCachedAndServedLocally(t *testing.T) {
	dir := t.TempDir()
	cache := NewAvatarCache(dir)
	calls := 0
	cache.client.Transport = avatarTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != "https://roomimg.stream.highwebmedia.com/ri/example.jpg" || req.Header.Get("Cookie") != "" {
			t.Fatalf("unsafe thumbnail request: %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(avatarPNG())), Header: make(http.Header)}, nil
	})
	key := streamer.StreamerKey{Platform: "chaturbate", Username: "example"}
	first := cache.Avatar(context.Background(), key)
	if !strings.HasPrefix(first, "data:image/jpeg;base64,") {
		t.Fatal("browser would need a remote avatar request")
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(first, "data:image/jpeg;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "jpeg" || cfg.Width != 128 || cfg.Height != 96 {
		t.Fatalf("avatar wasn't resized: %+v %s %v", cfg, format, err)
	}
	if cache.Avatar(context.Background(), key) != first || calls != 1 {
		t.Fatal("cache fetched the CDN again")
	}
	// Persisted cache survives a daemon restart.
	restarted := NewAvatarCache(dir)
	restarted.client.Transport = avatarTransport(func(*http.Request) (*http.Response, error) { t.Fatal("persisted cache missed"); return nil, nil })
	if restarted.Avatar(context.Background(), key) != first {
		t.Fatal("persisted avatar changed")
	}
	cache.retryAt[key.Username] = time.Now().Add(-time.Hour)
	old := time.Now().Add(-7 * time.Hour)
	_ = os.Chtimes(filepath.Join(dir, "chaturbate-example.jpg"), old, old)
	cache.client.Transport = avatarTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("gone"))}, nil
	})
	if cache.Avatar(context.Background(), key) != first || cache.Avatar(context.Background(), key) != first || calls != 2 {
		t.Fatal("failed refresh lost avatar or retried without backoff")
	}
}

func TestAvatarCannotFetchArbitraryHostsOrPages(t *testing.T) {
	c := NewAvatarCache(t.TempDir())
	c.client.Transport = avatarTransport(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected network request"); return nil, nil })
	for _, key := range []streamer.StreamerKey{{Platform: "twitch", Username: "example"}, {Platform: "chaturbate", Username: "../private"}, {Platform: "chaturbate", Username: "x?url=http://localhost"}} {
		if c.Avatar(context.Background(), key) != "" {
			t.Fatal("unsafe avatar identity accepted")
		}
	}
	for _, target := range []string{"https://evil.example/x.jpg", "http://roomimg.stream.highwebmedia.com/x.jpg", "https://127.0.0.1/x.jpg"} {
		u, _ := url.Parse(target)
		if c.client.CheckRedirect(&http.Request{URL: u}, nil) == nil {
			t.Fatalf("redirect allowed: %s", target)
		}
	}
	for _, raw := range [][]byte{[]byte(`<svg onload="alert(1)"></svg>`), []byte("not an image")} {
		if _, err := smallJPEG(raw); err == nil {
			t.Fatal("non-raster content accepted")
		}
	}
}
