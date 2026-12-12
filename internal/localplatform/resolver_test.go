package localplatform

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/vodlabs-io/recorder/internal/streamer"
)

func TestResolveChannels(t *testing.T) {
	for _, tc := range []struct{ input, platform, channelURL string }{
		{"https://www.youtube.com/@MyChannel/live", "youtube", "https://www.youtube.com/@mychannel/live"},
		{"https://www.youtube.com/channel/UCabcDEF123", "youtube", "https://www.youtube.com/channel/UCabcDEF123/live"},
		{"https://www.youtube.com/watch?v=AbC_def-12", "youtube", "https://www.youtube.com/watch?v=AbC_def-12"},
		{"https://www.twitch.tv/Example", "twitch", "https://www.twitch.tv/example"},
		{"https://kick.com/Example", "kick", "https://kick.com/example"},
		{"https://chaturbate.com/Example/", "chaturbate", "https://chaturbate.com/example/"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			ref, err := Resolve(streamer.StreamerRef{URL: tc.input})
			if err != nil {
				t.Fatal(err)
			}
			if ref.Platform != tc.platform || ref.URL != "" {
				t.Fatalf("unexpected ref: %+v", ref)
			}
			page, err := ChannelURL(ref.StreamerKey)
			if err != nil || page != tc.channelURL {
				t.Fatalf("got %s, %v; want %s", page, err, tc.channelURL)
			}
		})
	}
	for _, input := range []string{"https://127.0.0.1/admin", "http://twitch.tv/example", "https://twitch.tv.evil.test/example", "https://user@twitch.tv/example", "https://twitch.tv:444/example", "https://kick.com/a/videos", "https://api.vodlabs.io/channel/rumble/a", "https://youtube.com/watch?v=", "https://twitch.tv/a%2Fb"} {
		if _, err := Resolve(streamer.StreamerRef{URL: input}); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}

func TestCheckOnlyRunsFixedLocalExtractor(t *testing.T) {
	r := New()
	r.Run = func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		joined := strings.Join(args, " ")
		for _, flag := range []string{"--ignore-config", "--no-remote-components", "--js-runtimes bun", "-- https://www.twitch.tv/example"} {
			if !strings.Contains(joined, flag) {
				t.Errorf("missing %s: %v", flag, args)
			}
		}
		return []byte(`{"is_live":true,"title":"Broadcast","uploader":"Example","formats":[{"url":"https://cdn.example/live.m3u8","protocol":"m3u8_native","format_id":"720p","width":1280,"height":720,"vcodec":"avc1","acodec":"aac"},{"url":"https://cdn.example/video.m3u8","protocol":"m3u8_native","vcodec":"avc1","acodec":"none"}]}`), nil, nil
	}
	got, err := r.Check(context.Background(), streamer.StreamerKey{Platform: "twitch", Username: "example"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != streamer.StatusLive || len(got.Streams) != 1 || got.AvatarURL != "" {
		t.Fatalf("bad result: %+v", got)
	}
	if got.LiveMetadata.Title != "Broadcast" || got.Streams[0].ResHeight != 720 {
		t.Fatalf("lost metadata: %+v", got)
	}
}

func TestOfflineAndFailures(t *testing.T) {
	key := streamer.StreamerKey{Platform: "kick", Username: "example"}
	for _, tc := range []struct {
		body, stderr    string
		failed, wantErr bool
	}{
		{body: `{"is_live":false,"live_status":"was_live"}`},
		{stderr: "ERROR: Channel is offline", failed: true},
		{stderr: "ERROR: HTTP Error 403", failed: true, wantErr: true},
		{body: `{broken`, wantErr: true},
		{body: `{"is_live":true,"formats":[{"url":"https://cdn.test/video.m3u8","protocol":"m3u8_native","acodec":"none"}]}`, wantErr: true},
	} {
		r := New()
		r.Run = func(context.Context, ...string) ([]byte, []byte, error) {
			var err error
			if tc.failed {
				err = errors.New("exit status 1")
			}
			return []byte(tc.body), []byte(tc.stderr), err
		}
		got, err := r.Check(context.Background(), key, false)
		if (err != nil) != tc.wantErr {
			t.Fatalf("%+v: %v", tc, err)
		}
		if err == nil && got.Status != streamer.StatusOffline {
			t.Fatalf("expected offline: %+v", got)
		}
	}
}
