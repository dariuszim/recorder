package cloud

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vodlabs-io/recorder/internal/streamer"
	"github.com/vodlabs-io/recorder/internal/vlconfig"
	"github.com/vodlabs-io/recorder/internal/vlstate"
)

func TestLocalRetryNeverUsesCloud(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, _ := diffClient(t, "[streamers]\nchaturbate=['example']\n")
	_, kv := newTestKV(t)
	c.kv, c.store = kv, vlstate.NewStore(kv)
	c.localOnly = true
	c.httpClient = &http.Client{Transport: offlineTransport{}}
	c.local = &fakeLocal{}
	c.ceiling = newTokenBucket(ctx, ceilingLimit)
	if err := c.newSubscription(ctx); err != nil {
		t.Fatal(err)
	}
	previous := statusFetchRetryBackoff
	statusFetchRetryBackoff = time.Millisecond
	defer func() { statusFetchRetryBackoff = previous }()
	id := streamer.StreamerRef{StreamerKey: streamer.StreamerKey{Platform: "chaturbate", Username: "example"}}
	c.retryStatusFetch(ctx, c.logger.With("test", "local-retry"), c.limiterFor(ctx, id.Platform), id, kindStream)
	select {
	case state := <-c.StreamerCh:
		if state.StreamerRef != id {
			t.Fatalf("wrong local result: %v", state.StreamerRef)
		}
	default:
		t.Fatal("local retry failed to dispatch; must not fall through to the cloud")
	}
}

func TestLocalStartupNeverContactsCloud(t *testing.T) {
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(500) }))
	defer srv.Close()
	previous := apiBaseURL
	apiBaseURL = srv.URL
	defer func() { apiBaseURL = previous }()
	base, _ := diffClient(t, "[streamers]\n")
	nc, kv := newTestKV(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, err := Init(ctx, nc, kv, vlstate.NewStore(kv), base.streamersFile, srv.Client(), nil, vlconfig.CloudConfig{Logger: vlconfig.LoggerConfig{Mode: "off", Level: "error"}}, vlconfig.ScraperConfig{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !c.localOnly || c.sharedChecks || c.nc != nil || c.clientID != "" {
		t.Fatal("cloud identity or connection started")
	}
	if _, err := c.httpClient.Get(srv.URL); err == nil {
		t.Fatal("cloud HTTP transport accepted request")
	}
	if err := c.connect(); err == nil {
		t.Fatal("cloud NATS accepted connection")
	}
	if err := c.DoSigned(ctx, "POST", "/test", "", nil, nil); err == nil {
		t.Fatal("signed cloud operation accepted")
	}
	if requests.Load() != 0 {
		t.Fatalf("cloud received %d requests", requests.Load())
	}
}

func TestLocalSubscriptionAndInitialChecks(t *testing.T) {
	c, _ := diffClient(t, "[streamers]\ntwitch=['example']\nkick=['example']\nyoutube=['example']\nchaturbate=['example']\n")
	_, kv := newTestKV(t)
	c.kv, c.store = kv, vlstate.NewStore(kv)
	c.localOnly = true
	c.httpClient = &http.Client{Transport: offlineTransport{}}
	if err := c.newSubscription(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.InitStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, platform := range []string{"twitch", "kick", "youtube", "chaturbate"} {
		id := streamer.StreamerRef{StreamerKey: streamer.StreamerKey{Platform: platform, Username: "example"}}
		if !c.IsSubscribed(id) {
			t.Errorf("not subscribed: %s", id)
		}
	}
	if len(c.statusReqCh) != 4 {
		t.Fatalf("initial checks: %d", len(c.statusReqCh))
	}
	if c.nc != nil || c.stopScrapeHandler != nil || c.stopWatchHandler != nil {
		t.Fatal("cloud handlers started")
	}
}

func TestLocalSubscriptionNormalizesURLRules(t *testing.T) {
	c, _ := diffClient(t, "[streamers]\nurls=['https://www.twitch.tv/Example']\n[[rules]]\nurls=['https://www.twitch.tv/Example']\nrecord=false\n")
	_, kv := newTestKV(t)
	c.kv, c.store = kv, vlstate.NewStore(kv)
	c.localOnly = true
	if err := c.newSubscription(context.Background()); err != nil {
		t.Fatal(err)
	}
	ids := c.streamersFile.AllIDs()
	if len(ids) != 1 || ids[0].URL != "" || ids[0].String() != "twitch.example" {
		t.Fatalf("URLs not normalized: %+v", ids)
	}
	if c.streamersFile.OptionsFor(ids[0]).Record {
		t.Fatal("URL's record=false rule was lost")
	}
}
