// Package localplatform resolves only channels requested by this recorder's
// owner. yt-dlp talks directly to the platform; no VodLabs service is used.
package localplatform

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/vodlabs-io/recorder/internal/browsertls"
	"github.com/vodlabs-io/recorder/internal/platformauth"
	"github.com/vodlabs-io/recorder/internal/stream"
	"github.com/vodlabs-io/recorder/internal/streamer"
	"github.com/vodlabs-io/recorder/internal/vlconfig"
)

var namePattern = regexp.MustCompile(`^[\pL\pN_.-]{1,120}$`)
var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Resolve validates and normalizes locally, including offline channels. It
// never sends the submitted URL to a remote resolver.
func Resolve(id streamer.StreamerRef) (streamer.StreamerRef, error) {
	if id.URL != "" {
		u, err := url.Parse(id.URL)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
			return streamer.StreamerRef{}, errors.New("use an HTTPS channel URL on YouTube, Twitch, Kick or Chaturbate")
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		host := strings.ToLower(u.Hostname())
		switch host {
		case "youtube.com", "www.youtube.com", "m.youtube.com":
			id.Platform = "youtube"
			switch {
			case len(parts) >= 1 && strings.HasPrefix(parts[0], "@") && (len(parts) == 1 || len(parts) == 2 && parts[1] == "live"):
				id.Username = strings.TrimPrefix(parts[0], "@")
			case len(parts) == 2 && parts[0] == "channel" && idPattern.MatchString(parts[1]):
				id.Username = "ytchannel_" + hex.EncodeToString([]byte(parts[1]))
			case len(parts) == 1 && parts[0] == "watch" && idPattern.MatchString(u.Query().Get("v")):
				id.Username = "ytvideo_" + hex.EncodeToString([]byte(u.Query().Get("v")))
			default:
				return streamer.StreamerRef{}, errors.New("use a YouTube @handle, /channel/ID or /watch?v=ID URL")
			}
		case "twitch.tv", "www.twitch.tv", "m.twitch.tv":
			id.Platform = "twitch"
			id.Username = parts[0]
		case "kick.com", "www.kick.com":
			id.Platform = "kick"
			id.Username = parts[0]
		case "chaturbate.com", "www.chaturbate.com":
			id.Platform = "chaturbate"
			id.Username = parts[0]
		default:
			return streamer.StreamerRef{}, errors.New("local recording supports YouTube, Twitch, Kick and Chaturbate")
		}
		if id.Platform != "youtube" && len(parts) != 1 {
			return streamer.StreamerRef{}, errors.New("use the channel home URL")
		}
	}
	id.URL = ""
	id.Platform = strings.ToLower(id.Platform)
	id.Username = strings.ToLower(strings.TrimPrefix(id.Username, "@"))
	if !namePattern.MatchString(id.Username) {
		return streamer.StreamerRef{}, errors.New("invalid channel name")
	}
	switch id.Platform {
	case "youtube", "twitch", "kick", "chaturbate":
		return id, nil
	default:
		return streamer.StreamerRef{}, errors.New("local recording supports YouTube, Twitch, Kick and Chaturbate")
	}
}

func ChannelURL(key streamer.StreamerKey) (string, error) {
	id, err := Resolve(streamer.StreamerRef{StreamerKey: key})
	if err != nil {
		return "", err
	}
	switch id.Platform {
	case "youtube":
		for _, form := range []struct{ prefix, path string }{{"ytchannel_", "channel/"}, {"ytvideo_", "watch?v="}} {
			if strings.HasPrefix(id.Username, form.prefix) {
				raw, err := hex.DecodeString(strings.TrimPrefix(id.Username, form.prefix))
				if err != nil || !idPattern.Match(raw) {
					return "", errors.New("invalid encoded YouTube identity")
				}
				suffix := ""
				if form.prefix == "ytchannel_" {
					suffix = "/live"
				}
				return "https://www.youtube.com/" + form.path + string(raw) + suffix, nil
			}
		}
		return "https://www.youtube.com/@" + url.PathEscape(id.Username) + "/live", nil
	case "twitch":
		return "https://www.twitch.tv/" + id.Username, nil
	case "kick":
		return "https://kick.com/" + id.Username, nil
	default:
		return "https://chaturbate.com/" + id.Username + "/", nil
	}
}

// Platforms exposes only logins supported by the local extractor.
func Platforms() []vlconfig.Platform {
	return []vlconfig.Platform{
		{Name: "youtube", DisplayName: "YouTube", ChannelURL: "https://www.youtube.com/@{username}/live", Local: true},
		{Name: "twitch", DisplayName: "Twitch", ChannelURL: "https://www.twitch.tv/{username}", Local: true},
		{Name: "kick", DisplayName: "Kick", ChannelURL: "https://kick.com/{username}", Local: true},
		vlconfig.WithEmbeddedLogin(vlconfig.Platform{Name: "chaturbate", DisplayName: "Chaturbate", ChannelURL: "https://chaturbate.com/{username}/", Local: true}),
	}
}

type Runner func(context.Context, ...string) ([]byte, []byte, error)
type CookieRunner func(context.Context, []byte, ...string) ([]byte, []byte, error)

type CookieStore interface {
	Get(string) (platformauth.Session, bool)
}

type AvatarSource interface {
	Avatar(context.Context, streamer.StreamerKey) string
}

type Resolver struct {
	ChaturbateClient *http.Client
	Run              Runner
	RunWithCookies   CookieRunner
	Cookies          CookieStore
	Avatars          AvatarSource
	slots            chan struct{}
}

func New(stores ...CookieStore) *Resolver {
	r := &Resolver{
		Run: run, RunWithCookies: runWithCookies,
		Avatars: NewAvatarCache(vlconfig.DefaultCacheFilePath("avatars")),
		ChaturbateClient: &http.Client{
			Timeout: 15 * time.Second, Transport: browsertls.Wrap(nil),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		slots: make(chan struct{}, 2),
	}
	if len(stores) > 0 {
		r.Cookies = stores[0]
	}
	return r
}

// limitedBuffer prevents a malformed extractor response from exhausting RAM.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 8<<20 {
		return 0, errors.New("extractor output exceeds 8 MiB")
	}
	return b.Buffer.Write(p)
}
func run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, "yt-dlp", args...)
	var out, stderr limitedBuffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	return out.Bytes(), stderr.Bytes(), err
}

func (r *Resolver) Check(ctx context.Context, key streamer.StreamerKey, fresh bool) (state streamer.StreamerState, checkErr error) {
	page, err := ChannelURL(key)
	if err != nil {
		return streamer.StreamerState{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	state = streamer.StreamerState{StreamerRef: streamer.StreamerRef{StreamerKey: key}, Status: streamer.StatusOffline}
	defer func() {
		if r.Avatars != nil {
			state.AvatarURL = r.Avatars.Avatar(ctx, key)
		}
	}()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return streamer.StreamerState{}, ctx.Err()
	}
	if key.Platform == "chaturbate" && r.ChaturbateClient != nil {
		return r.checkChaturbate(ctx, key)
	}
	args := []string{"--ignore-config", "--no-cache-dir", "--no-remote-components", "--js-runtimes", "bun", "--no-playlist", "--skip-download", "--dump-single-json", "--no-warnings", "--socket-timeout", "15", "--retries", "1"}
	if key.Platform == "chaturbate" {
		// The CDN rejects non-browser TLS, and also a browser hello that asks
		// for gzip. This must cover playlist extraction, not just recording.
		args = append(args, "--impersonate", "chrome", "--add-headers", "Accept-Encoding:")
	}
	args = append(args, "--", page)
	var out, stderr []byte
	if key.Platform == "chaturbate" && r.Cookies != nil {
		if session, ok := r.Cookies.Get("chaturbate"); ok {
			jar, jarErr := chaturbateCookies(session.Cookies, time.Now())
			if jarErr != nil {
				return state, jarErr
			}
			if len(jar) > 0 {
				out, stderr, err = r.RunWithCookies(ctx, jar, args...)
			} else {
				out, stderr, err = r.Run(ctx, args...)
			}
		} else {
			out, stderr, err = r.Run(ctx, args...)
		}
	} else {
		out, stderr, err = r.Run(ctx, args...)
	}
	if ctx.Err() != nil {
		return state, ctx.Err()
	}
	if err != nil {
		msg := strings.ToLower(string(stderr))
		// Only definite offline replies end an existing session. A timeout,
		// anti-bot challenge or extractor failure must remain an error.
		for _, offline := range []string{"is offline", "not currently live", "channel is not live", "currently offline", "user is offline", "no live streams", "will begin in"} {
			if strings.Contains(msg, offline) {
				return state, nil
			}
		}
		return state, fmt.Errorf("local yt-dlp check failed for %s (check the platform or update the image): %w", key, err)
	}
	return decode(key, out)
}

type format struct {
	URL         string            `json:"url"`
	ManifestURL string            `json:"manifest_url"`
	Protocol    string            `json:"protocol"`
	ID          string            `json:"format_id"`
	Width       int               `json:"width"`
	Height      int               `json:"height"`
	VCodec      string            `json:"vcodec"`
	ACodec      string            `json:"acodec"`
	Headers     map[string]string `json:"http_headers"`
}

func decode(key streamer.StreamerKey, raw []byte) (streamer.StreamerState, error) {
	var info struct {
		Live       bool              `json:"is_live"`
		LiveStatus string            `json:"live_status"`
		Title      string            `json:"title"`
		Uploader   string            `json:"uploader"`
		Release    int64             `json:"release_timestamp"`
		Headers    map[string]string `json:"http_headers"`
		Formats    []format          `json:"formats"`
		format
	}
	s := streamer.StreamerState{StreamerRef: streamer.StreamerRef{StreamerKey: key}, Status: streamer.StatusOffline}
	if err := json.Unmarshal(raw, &info); err != nil {
		return s, fmt.Errorf("invalid yt-dlp JSON: %w", err)
	}
	if !info.Live && info.LiveStatus != "is_live" {
		return s, nil
	}
	for _, f := range append(info.Formats, info.format) {
		// Chaturbate publishes video and audio as separate HLS renditions.
		// Keep the master so the HLS writer can select and join both tracks;
		// handing it a video-only media URL loses the audio group entirely.
		separateAudio := key.Platform == "chaturbate" && f.ACodec == "none" && f.ManifestURL != ""
		if !strings.HasPrefix(f.Protocol, "m3u8") || f.VCodec == "none" || (f.ACodec == "none" && !separateAudio) {
			continue
		}
		mediaURL := f.URL
		if separateAudio {
			mediaURL = f.ManifestURL
		}
		u, err := url.Parse(mediaURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			continue
		}
		s.Streams = append(s.Streams, stream.Stream{URL: mediaURL, QualityID: f.ID, ResWidth: f.Width, ResHeight: f.Height, Format: stream.FormatHLS})
		if len(s.Headers) == 0 {
			s.Headers = mediaHeaders(info.Headers)
			for k, v := range mediaHeaders(f.Headers) {
				s.Headers[k] = v
			}
		}
	}
	if len(s.Streams) == 0 {
		return s, errors.New("live stream has no muxed HLS format supported by the local recorder")
	}
	if len(s.Headers) == 0 {
		s.Headers = mediaHeaders(info.Headers)
	}
	s.Status = streamer.StatusLive
	s.DisplayName = info.Uploader
	s.LiveMetadata = streamer.LiveMetadata{Platform: key.Platform, Title: info.Title, DisplayName: info.Uploader, StartedAt: info.Release}
	return s, nil
}

// Never relay extractor credentials into stream state or arbitrary CDN requests.
func mediaHeaders(in map[string]string) map[string]string {
	out := make(map[string]string)
	for k, v := range in {
		switch strings.ToLower(k) {
		case "user-agent", "referer", "origin", "accept", "accept-language":
			out[http.CanonicalHeaderKey(k)] = v
		}
	}
	return out
}
