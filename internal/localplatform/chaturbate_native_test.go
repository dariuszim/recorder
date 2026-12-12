package localplatform

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vodlabs-io/recorder/internal/platformauth"
	"github.com/vodlabs-io/recorder/internal/streamer"
)

type cbTransport func(*http.Request) (*http.Response, error)

func (f cbTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestChaturbateNativeLeavesMasterTokenUnused(t *testing.T) {
	raw, err := os.ReadFile("testdata/chaturbate-edge.json")
	if err != nil {
		t.Fatal(err)
	}
	r := New(memoryCookies{[]platformauth.Cookie{{Name: "sessionid", Value: "private-fixture"}, {Name: "foreign", Value: "not-for-chaturbate", Domain: "unrelated.example"}, {Name: "expired", Value: "expired", Expires: time.Now().Unix() - 10}}})
	r.Avatars = noAvatar{}
	r.Run = func(context.Context, ...string) ([]byte, []byte, error) {
		t.Fatal("yt-dlp must not consume the one-use master token")
		return nil, nil, nil
	}
	calls := 0
	r.ChaturbateClient = &http.Client{Transport: cbTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != "https://chaturbate.com/get_edge_hls_url_ajax/" || req.Method != "POST" {
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL)
		}
		body, _ := io.ReadAll(req.Body)
		if string(body) != "room_slug=example" || req.Header.Get("Cookie") != "sessionid=private-fixture" || !strings.Contains(req.UserAgent(), "Chrome/") {
			t.Fatal("missing room, scoped login or browser agent")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: make(http.Header), Request: req}, nil
	})}
	s, err := r.Check(context.Background(), streamer.StreamerKey{Platform: "chaturbate", Username: "example"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || s.Status != streamer.StatusLive || len(s.Streams) != 1 || !strings.Contains(s.Streams[0].URL, "fixture-single-use") {
		t.Fatalf("master URL not passed directly to recorder: %v", s)
	}
	if s.Headers["Cookie"] != "" {
		t.Fatal("login leaked into CDN headers")
	}
}

func TestChaturbateNativeStatusAndCDNValidation(t *testing.T) {
	for _, tc := range []struct {
		body   string
		status streamer.LiveStatus
		fail   bool
	}{
		{`{"room_status":"offline"}`, streamer.StatusOffline, false},
		{`{"room_status":"private"}`, streamer.StatusRestricted, false},
		{`{"room_status":"away"}`, streamer.StatusPaused, false},
		{`{"room_status":"public","url":"http://127.0.0.1/private"}`, streamer.StatusOffline, true},
		{`{"room_status":"public","url":"https://mmcdn.com.evil.example/live"}`, streamer.StatusOffline, true},
		{`{"room_status":"public"}`, streamer.StatusOffline, true},
	} {
		r := New()
		r.Avatars = noAvatar{}
		r.ChaturbateClient = &http.Client{Transport: cbTransport(func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header), Request: req}, nil
		})}
		s, err := r.Check(context.Background(), streamer.StreamerKey{Platform: "chaturbate", Username: "example"}, false)
		if (err != nil) != tc.fail || s.Status != tc.status {
			t.Fatalf("body %s: status=%s, err=%v", tc.body, s.Status, err)
		}
	}
}
