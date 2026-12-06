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
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"time"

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

// Platforms intentionally excludes the upstream login flows: this initial
// local backend records public streams and never exports stored cookies.
func Platforms() []vlconfig.Platform {
	return []vlconfig.Platform{
		{Name: "youtube", DisplayName: "YouTube", ChannelURL: "https://www.youtube.com/@{username}/live", Local: true},
		{Name: "twitch", DisplayName: "Twitch", ChannelURL: "https://www.twitch.tv/{username}", Local: true},
		{Name: "kick", DisplayName: "Kick", ChannelURL: "https://kick.com/{username}", Local: true},
		{Name: "chaturbate", DisplayName: "Chaturbate", ChannelURL: "https://chaturbate.com/{username}/", Local: true},
	}
}

type Runner func(context.Context, ...string) ([]byte, []byte, error)

type Resolver struct {
	Run   Runner
	slots chan struct{}
}

func New() *Resolver { return &Resolver{Run: run, slots: make(chan struct{}, 2)} }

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

func (r *Resolver) Check(ctx context.Context, key streamer.StreamerKey, fresh bool) (streamer.StreamerState, error) {
	page, err := ChannelURL(key)
	if err != nil {
		return streamer.StreamerState{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return streamer.StreamerState{}, ctx.Err()
	}
	out, stderr, err := r.Run(ctx, "--ignore-config", "--no-remote-components", "--js-runtimes", "bun", "--no-playlist", "--skip-download", "--dump-single-json", "--no-warnings", "--socket-timeout", "15", "--retries", "1", "--", page)
	state := streamer.StreamerState{StreamerRef: streamer.StreamerRef{StreamerKey: key}, Status: streamer.StatusOffline}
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
	URL      string            `json:"url"`
	Protocol string            `json:"protocol"`
	ID       string            `json:"format_id"`
	Width    int               `json:"width"`
	Height   int               `json:"height"`
	VCodec   string            `json:"vcodec"`
	ACodec   string            `json:"acodec"`
	Headers  map[string]string `json:"http_headers"`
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
		// The recorder expects muxed HLS. Separate DASH audio/video requires a
		// different writer and is deliberately refused instead of recording silence.
		if !strings.HasPrefix(f.Protocol, "m3u8") || f.VCodec == "none" || f.ACodec == "none" {
			continue
		}
		u, err := url.Parse(f.URL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			continue
		}
		s.Streams = append(s.Streams, stream.Stream{URL: f.URL, QualityID: f.ID, ResWidth: f.Width, ResHeight: f.Height, Format: stream.FormatHLS})
		if len(s.Headers) == 0 {
			s.Headers = f.Headers
		}
	}
	if len(s.Streams) == 0 {
		return s, errors.New("live stream has no muxed HLS format supported by the local recorder")
	}
	if len(s.Headers) == 0 {
		s.Headers = info.Headers
	}
	s.Status = streamer.StatusLive
	s.DisplayName = info.Uploader
	s.LiveMetadata = streamer.LiveMetadata{Platform: key.Platform, Title: info.Title, DisplayName: info.Uploader, StartedAt: info.Release}
	return s, nil
}
