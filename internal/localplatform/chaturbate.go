package localplatform

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/vodlabs-io/recorder/internal/stream"
	"github.com/vodlabs-io/recorder/internal/streamer"
	"github.com/vodlabs-io/recorder/internal/useragent"
)

// checkChaturbate obtains a fresh master URL without opening it. The CDN's
// master token is single-use: yt-dlp consumes it while enumerating formats,
// so passing its manifest_url to the recorder produces a 403. The HLS writer
// must be the first consumer, and must see the master to join separate audio.
func (r *Resolver) checkChaturbate(ctx context.Context, key streamer.StreamerKey) (streamer.StreamerState, error) {
	s := streamer.StreamerState{StreamerRef: streamer.StreamerRef{StreamerKey: key}, Status: streamer.StatusOffline}
	form := url.Values{"room_slug": {key.Username}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://chaturbate.com/get_edge_hls_url_ajax/", strings.NewReader(form.Encode()))
	if err != nil {
		return s, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("User-Agent", useragent.Fallback)
	req.Header.Set("Referer", "https://chaturbate.com/"+key.Username+"/")
	if r.Cookies != nil {
		if session, ok := r.Cookies.Get("chaturbate"); ok {
			// Use the same scoped/expiry validation as the extractor jar. Cookie
			// values are sent only to this fixed platform endpoint.
			now := time.Now()
			if _, err := chaturbateCookies(session.Cookies, now); err != nil {
				return s, err
			}
			for _, c := range session.Cookies {
				if c.Domain != "" && strings.TrimPrefix(strings.ToLower(c.Domain), ".") != "chaturbate.com" {
					continue
				}
				if c.Expires > 0 && c.Expires <= now.Unix() {
					continue
				}
				if c.Path != "" && !strings.HasPrefix(req.URL.Path, c.Path) {
					continue
				}
				req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
			}
		}
	}
	resp, err := r.ChaturbateClient.Do(req)
	if err != nil {
		return s, fmt.Errorf("local Chaturbate status request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return s, fmt.Errorf("local Chaturbate status: HTTP %d", resp.StatusCode)
	}
	var result struct {
		URL    string `json:"url"`
		Status string `json:"room_status"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return s, fmt.Errorf("invalid Chaturbate status: %w", err)
	}
	if result.URL == "" {
		switch result.Status {
		case "offline":
			return s, nil
		case "away":
			s.Status = streamer.StatusPaused
			return s, nil
		case "private", "hidden", "password protected":
			s.Status = streamer.StatusRestricted
			return s, nil
		default:
			return s, fmt.Errorf("Chaturbate returned no stream URL (status %q)", result.Status)
		}
	}
	u, err := url.Parse(result.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || !strings.HasSuffix(strings.ToLower(u.Hostname()), ".mmcdn.com") || u.Port() != "" {
		return s, fmt.Errorf("Chaturbate returned an unexpected CDN address")
	}
	s.Status = streamer.StatusLive
	s.Headers = map[string]string{"User-Agent": useragent.Fallback, "Referer": "https://chaturbate.com/" + key.Username + "/"}
	s.Streams = stream.List{{URL: result.URL, QualityID: "auto", Format: stream.FormatHLS}}
	s.LiveMetadata = streamer.LiveMetadata{Platform: key.Platform, DisplayName: key.Username}
	return s, nil
}
