package localplatform

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vodlabs-io/recorder/internal/platformauth"
	"github.com/vodlabs-io/recorder/internal/streamer"
)

type memoryCookies struct{ cookies []platformauth.Cookie }

func (s memoryCookies) Get(platform string) (platformauth.Session, bool) {
	if platform != "chaturbate" {
		panic("requested another platform's credentials")
	}
	return platformauth.Session{Platform: platform, Cookies: s.cookies}, true
}

type noAvatar struct{}

func (noAvatar) Avatar(context.Context, streamer.StreamerKey) string { return "" }

func TestChaturbateCookieExtraction(t *testing.T) {
	r := New(memoryCookies{[]platformauth.Cookie{{Name: "sessionid", Value: "private-test-session"}, {Name: "other", Value: "foreign", Domain: "unrelated.example"}}})
	r.ChaturbateClient = nil
	r.Avatars = noAvatar{}
	r.Run = func(context.Context, ...string) ([]byte, []byte, error) {
		t.Fatal("signed-out extractor used")
		return nil, nil, nil
	}
	called := false
	r.RunWithCookies = func(_ context.Context, jar []byte, args ...string) ([]byte, []byte, error) {
		called = true
		command := strings.Join(args, " ")
		if !strings.Contains(command, "--impersonate chrome --add-headers Accept-Encoding:") {
			t.Fatal("Chaturbate playlist extraction lacks browser TLS or enables compression")
		}
		if !strings.Contains(string(jar), "chaturbate.com\tFALSE\t/\tTRUE\t0\tsessionid\tprivate-test-session") {
			t.Fatal("missing domain-scoped secure cookie")
		}
		if strings.Contains(string(jar), "foreign") || strings.Contains(strings.Join(args, " "), "private-test-session") {
			t.Fatal("credentials leaked outside the private jar")
		}
		return []byte(`{"is_live":true,"http_headers":{"Cookie":"private-test-session","Authorization":"Bearer token","User-Agent":"test-agent"},"formats":[{"url":"https://cdn.example/live.m3u8","protocol":"m3u8_native","http_headers":{"Cookie":"private-test-session","Referer":"https://chaturbate.com/example/"}}]}`), nil, nil
	}
	got, err := r.Check(context.Background(), streamer.StreamerKey{Platform: "chaturbate", Username: "example"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !called || got.Status != streamer.StatusLive {
		t.Fatalf("unexpected result: %+v", got)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "private-test-session") || strings.Contains(string(raw), "Bearer token") {
		t.Fatal("extractor credentials leaked into stream state")
	}
	if got.Headers["Referer"] != "https://chaturbate.com/example/" {
		t.Fatal("media referer lost")
	}
}

func TestChaturbateCookiesNeverUsedForOtherPlatforms(t *testing.T) {
	r := New(memoryCookies{[]platformauth.Cookie{{Name: "sessionid", Value: "secret"}}})
	r.RunWithCookies = func(context.Context, []byte, ...string) ([]byte, []byte, error) {
		t.Fatal("cookie runner used for Twitch")
		return nil, nil, nil
	}
	r.Run = func(context.Context, ...string) ([]byte, []byte, error) { return []byte(`{"is_live":false}`), nil, nil }
	if _, err := r.Check(context.Background(), streamer.StreamerKey{Platform: "twitch", Username: "example"}, false); err != nil {
		t.Fatal(err)
	}
}

func TestChaturbateJarValidation(t *testing.T) {
	now := time.Now()
	jar, err := chaturbateCookies([]platformauth.Cookie{
		{Name: "sessionid", Value: "secret", Domain: ".chaturbate.com", HTTPOnly: true},
		{Name: "old", Value: "expired", Expires: now.Unix() - 10},
		{Name: "foreign", Value: "foreign", Domain: "evilchaturbate.com"},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(jar), "#HttpOnly_.chaturbate.com\tTRUE") || strings.Contains(string(jar), "expired") || strings.Contains(string(jar), "foreign") {
		t.Fatal("invalid cookie selection")
	}
	for _, cookie := range []platformauth.Cookie{{Name: "bad\nname", Value: "secret"}, {Name: "sessionid", Value: "secret\tvalue"}, {Name: "sessionid", Value: "secret", Path: "/\n"}} {
		_, err := chaturbateCookies([]platformauth.Cookie{cookie}, now)
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("unsafe format accepted or secret included in error")
		}
	}
}

func TestChaturbateLoginDescriptor(t *testing.T) {
	for _, p := range Platforms() {
		if p.Name == "chaturbate" {
			if p.Login == nil || p.Login.SessionCookie != "sessionid" || len(p.Login.CookieDomains) != 1 || p.Login.CookieDomains[0] != "chaturbate.com" {
				t.Fatal("Chaturbate paste-login capability missing")
			}
		} else if p.Login != nil {
			t.Fatalf("unsupported login enabled: %s", p.Name)
		}
	}
}

func TestChaturbateFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/chaturbate-live.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := decode(streamer.StreamerKey{Platform: "chaturbate", Username: "example"}, raw)
	if err != nil || got.Status != streamer.StatusLive || len(got.Streams) != 1 || got.Streams[0].ResHeight != 720 {
		t.Fatalf("fixture: %+v %v", got, err)
	}
}

type fixedAvatar string

func TestChaturbateSplitAudioKeepsMaster(t *testing.T) {
	raw, err := os.ReadFile("testdata/chaturbate-split-live.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := decode(streamer.StreamerKey{Platform: "chaturbate", Username: "example"}, raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Streams) != 1 || got.Streams[0].URL != "https://edge.example/master.m3u8" || got.Streams[0].ResHeight != 720 {
		t.Fatalf("must record the master with its audio rendition: %v", got.Streams)
	}
}

func (a fixedAvatar) Avatar(context.Context, streamer.StreamerKey) string { return string(a) }

func TestChaturbateOfflineStillHasLocalAvatar(t *testing.T) {
	r := New()
	r.ChaturbateClient = nil
	r.Avatars = fixedAvatar("data:image/jpeg;base64,bG9jYWw=")
	r.Run = func(context.Context, ...string) ([]byte, []byte, error) {
		return nil, []byte("Room is currently offline"), errors.New("exit status 1")
	}
	got, err := r.Check(context.Background(), streamer.StreamerKey{Platform: "chaturbate", Username: "example"}, false)
	if err != nil || got.Status != streamer.StatusOffline || got.AvatarURL == "" {
		t.Fatalf("offline avatar lost: %+v %v", got, err)
	}
}
