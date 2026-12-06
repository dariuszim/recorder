package cloud

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/vodlabs-io/recorder/internal/streamer"
	"github.com/vodlabs-io/recorder/internal/vlstate"
)

var errLocalOnly = errors.New("cloud access is disabled in this local fork")

type offlineTransport struct{}

func (offlineTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, errLocalOnly }

// runLocalPoll checks only this recorder's configured channels. Per-platform
// lanes pace the requests, and yt-dlp bounds parallel extraction to two jobs.
func (c *Client) runLocalPoll(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ids, _ := c.subscriptions.Load().(streamer.StreamerRefs)
			for _, id := range ids {
				doc, err := vlstate.GetStreamerDoc(ctx, c.kv, id.StreamerKey)
				if err != nil || (!doc.Monitor && !doc.Record) || doc.ActiveSessionID != "" {
					continue
				}
				select {
				case c.statusReqCh <- id:
				case <-ctx.Done():
					return
				default:
				}
			}
		}
	}
}
