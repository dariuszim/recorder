package localplatform

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/vodlabs-io/recorder/internal/platformauth"
)

// chaturbateCookies creates a Netscape jar in memory. Pasted Cookie headers
// have no domain, so those entries are pinned to chaturbate.com, HTTPS only.
func chaturbateCookies(cookies []platformauth.Cookie, now time.Time) ([]byte, error) {
	var b strings.Builder
	b.WriteString("# Netscape HTTP Cookie File\n")
	count := 0
	for _, c := range cookies {
		domain := strings.ToLower(c.Domain)
		if domain == "" {
			domain = "chaturbate.com"
		}
		bare := strings.TrimPrefix(domain, ".")
		if bare != "chaturbate.com" && !strings.HasSuffix(bare, ".chaturbate.com") {
			continue
		}
		if c.Expires > 0 && c.Expires <= now.Unix() {
			continue
		}
		path := c.Path
		if path == "" {
			path = "/"
		}
		if strings.ContainsAny(domain+path+c.Name+c.Value, "\t\r\n\x00") || !strings.HasPrefix(path, "/") || (&http.Cookie{Name: c.Name, Value: c.Value}).Valid() != nil {
			return nil, errors.New("invalid Chaturbate cookie format; paste a fresh Cookie header")
		}
		subdomains := "FALSE"
		if strings.HasPrefix(domain, ".") {
			subdomains = "TRUE"
		}
		if c.HTTPOnly {
			domain = "#HttpOnly_" + domain
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\tTRUE\t%d\t%s\t%s\n", domain, subdomains, path, max(c.Expires, 0), c.Name, c.Value)
		count++
	}
	if count == 0 {
		return nil, nil
	}
	return []byte(b.String()), nil
}
