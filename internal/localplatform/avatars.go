package localplatform

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/vodlabs-io/recorder/internal/netguard"
	"github.com/vodlabs-io/recorder/internal/streamer"
	"golang.org/x/image/draw"
)

const avatarHost = "roomimg.stream.highwebmedia.com"

var chaturbateName = regexp.MustCompile(`^[a-z0-9_]{1,120}$`)

// AvatarCache downloads only the fixed Chaturbate room-thumbnail endpoint.
// No browser request, cookie or arbitrary source URL is forwarded to the CDN.
// Small JPEG data URLs work with the existing same-origin CSP and NATS clients.
type AvatarCache struct {
	dir     string
	client  *http.Client
	mu      sync.Mutex
	retryAt map[string]time.Time
}

func NewAvatarCache(dir string) *AvatarCache {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 5 * time.Second, ControlContext: netguard.ControlContext}).DialContext
	return &AvatarCache{dir: dir, retryAt: map[string]time.Time{}, client: &http.Client{
		Timeout: 5 * time.Second, Transport: netguard.Transport(t),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 2 || req.URL.Scheme != "https" || req.URL.Host != avatarHost || req.URL.User != nil {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}}
}

func (c *AvatarCache) Avatar(ctx context.Context, key streamer.StreamerKey) string {
	if key.Platform != "chaturbate" || !chaturbateName.MatchString(key.Username) {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	path := filepath.Join(c.dir, "chaturbate-"+key.Username+".jpg")
	cached := readAvatar(path)
	now := time.Now()
	if stat, err := os.Stat(path); err == nil && len(cached) > 0 && now.Sub(stat.ModTime()) < 6*time.Hour {
		return avatarData(cached)
	}
	if now.Before(c.retryAt[key.Username]) {
		return avatarData(cached)
	}
	c.retryAt[key.Username] = now.Add(10 * time.Minute)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+avatarHost+"/ri/"+key.Username+".jpg", nil)
	if err != nil {
		return avatarData(cached)
	}
	req.Header.Set("Accept", "image/jpeg,image/png,image/*;q=0.8")
	resp, err := c.client.Do(req)
	if err != nil {
		return avatarData(cached)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return avatarData(cached)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		return avatarData(cached)
	}
	data, err := smallJPEG(raw)
	if err != nil {
		return avatarData(cached)
	}
	if os.MkdirAll(c.dir, 0700) == nil {
		if f, err := os.CreateTemp(c.dir, ".avatar-"); err == nil {
			name := f.Name()
			_, writeErr := f.Write(data)
			closeErr := f.Close()
			if writeErr == nil && closeErr == nil {
				_ = os.Rename(name, path)
			}
			_ = os.Remove(name)
		}
	}
	return avatarData(data)
}

func readAvatar(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err != nil || len(data) > 64<<10 || len(data) < 3 || !bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
		return nil
	}
	return data
}

func avatarData(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b)
}

func smallJPEG(raw []byte) ([]byte, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, io.ErrUnexpectedEOF
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	w, h := cfg.Width, cfg.Height
	if w > 128 || h > 128 {
		if w >= h {
			h = max(1, h*128/w)
			w = 128
		} else {
			w = max(1, w*128/h)
			h = 128
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
