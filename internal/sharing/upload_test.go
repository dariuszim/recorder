package sharing

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeCache is the share cache's Worker: it takes a piece with a Bearer
// token, checks its hash, and answers with a receipt.
type fakeCache struct {
	mu     sync.Mutex
	pieces map[string][]byte // path → body
}

func (c *fakeCache) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut || !strings.HasPrefix(r.URL.Path, "/v1/pieces/") {
		http.Error(w, `{"error":"not_found"}`, http.StatusNotFound)
		return
	}
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	body, _ := io.ReadAll(r.Body)
	if tok == "refuse" {
		w.WriteHeader(http.StatusUnprocessableEntity)
		io.WriteString(w, `{"error":"hash_mismatch"}`)
		return
	}
	if tok == "expired" {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":"expired"}`)
		return
	}
	c.mu.Lock()
	c.pieces[r.URL.Path] = body
	c.mu.Unlock()
	sum := sha256.Sum256(body)
	json.NewEncoder(w).Encode(map[string]string{"receipt": "rc." + tok + "." + hex.EncodeToString(sum[:4])})
}

// cacheClient reaches srv under the name cache.test, as the real client
// reaches the Worker under its own name.
func cacheClient(srv *httptest.Server) *http.Client {
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	addr := srv.Listener.Addr().String()
	return &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "example.com"},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
}

func TestUploadsServeJobs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b, a := newFakeBackend(), &archive{t: t, root: t.TempDir()}
	dir := a.add(vodSpec{platform: "twitch", username: "one", session: "s1", start: t0, access: "signed_out",
		sizes: []int{70_000}})
	s := newTestService(t, b, a, linked(true))
	if err := s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := s.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	var file fileEntry
	for _, fe := range s.st.Files {
		file = fe
	}
	data, err := os.ReadFile(dir + "/vod.mp4")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	pieceHash := hex.EncodeToString(sum[:])

	cache := &fakeCache{pieces: map[string][]byte{}}
	srv := httptest.NewTLSServer(cache)
	defer srv.Close()
	s.transfer = cacheClient(srv)

	job := func(id, token, hash, fileSHA string) uploadJob {
		return uploadJob{ID: id, File: fileSHA, Index: 0, Offset: 0, Length: int64(len(data)), SHA256: hash,
			URL: "https://cache.test/v1/pieces/" + fileSHA + "/0", Token: token, ExpiresAt: time.Now().Add(time.Minute)}
	}
	b.mu.Lock()
	b.jobs = []uploadJob{
		job("j-ok", "tok1", pieceHash, file.SHA256),
		job("j-gone", "tok3", pieceHash, strings.Repeat("cd", 32)), // a file this Recorder doesn't have
		job("j-refused", "refuse", pieceHash, file.SHA256),         // the cache refuses it
		job("j-expired", "expired", pieceHash, file.SHA256),        // the token ran out
		{ID: "j-http", File: file.SHA256, Length: int64(len(data)), SHA256: pieceHash, URL: "http://cache.test/x"},
	}
	b.mu.Unlock()

	go s.runUploads(ctx)
	waitReports := func(want int) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			b.mu.Lock()
			n := len(b.done) + len(b.failed)
			b.mu.Unlock()
			if n >= want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("reports: done %v failed %v", b.done, b.failed)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitReports(5)
	// Last, a piece that isn't what the file holds now. A poke stands in for
	// the pass that would wake the uploader before its 15 s pause is over.
	b.mu.Lock()
	b.jobs = []uploadJob{job("j-rot", "tok2", strings.Repeat("ab", 32), file.SHA256)}
	b.mu.Unlock()
	s.pokeUploads()
	waitReports(6)
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.done) != 1 || b.done[0].Job != "j-ok" || !strings.HasPrefix(b.done[0].Receipt, "rc.tok1.") {
		t.Fatalf("done: %v", b.done)
	}
	want := map[string]string{"j-rot": failHash, "j-gone": failMissing, "j-refused": failHash,
		"j-expired": failUpload, "j-http": failUpload}
	for _, f := range b.failed {
		if want[f.Job] != f.Reason {
			t.Errorf("%s failed as %q, want %q", f.Job, f.Reason, want[f.Job])
		}
		delete(want, f.Job)
	}
	if len(want) != 0 {
		t.Errorf("not reported: %v", want)
	}
	cache.mu.Lock()
	got := cache.pieces["/v1/pieces/"+file.SHA256+"/0"]
	cache.mu.Unlock()
	if string(got) != string(data) {
		t.Fatal("the cache didn't get the piece")
	}
	for _, r := range b.workReqs {
		if r.Max > uploadSlots || r.Wait > 9 {
			t.Fatalf("a poll asked for %d jobs, waiting %d s", r.Max, r.Wait)
		}
	}
	// The piece that no longer matched sends the file back for hashing.
	s.mu.Lock()
	_, kept := s.st.Files[dir+"/vod.mp4"]
	up := s.up.status
	s.mu.Unlock()
	if kept {
		t.Error("a file whose piece didn't match is still taken as hashed")
	}
	if up.Pieces != 1 || up.Bytes != int64(len(data)) || up.Cache != "on" {
		t.Errorf("status: %+v", up)
	}
}

func TestUploadsIdleWithoutShares(t *testing.T) {
	b, a := newFakeBackend(), &archive{t: t, root: t.TempDir()}
	s := newTestService(t, b, a, linked(true))
	if s.uploadsWanted() {
		t.Fatal("polling with Sharing off")
	}
	if err := s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if s.uploadsWanted() {
		t.Fatal("polling while the backend holds nothing")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(1 << 20)
	start := time.Now()
	n, err := io.Copy(io.Discard, l.Reader(context.Background(), strings.NewReader(strings.Repeat("x", 768<<10))))
	if err != nil || n != 768<<10 {
		t.Fatal(n, err)
	}
	// The first 256 KiB go at once; the other 512 KiB take half a second.
	if d := time.Since(start); d < 400*time.Millisecond || d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
	l.SetRate(0)
	if err := l.Wait(context.Background(), 64<<20); err != nil {
		t.Fatal(err)
	}
}

func TestCheckCacheURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://cache.example/v1/pieces/a/0": true,
		"http://cache.example/v1":             false,
		"https://127.0.0.1/v1":                false,
		"https://localhost/v1":                false,
		"https://user@cache.example/":         false,
		"file:///etc/passwd":                  false,
	} {
		if (CheckCacheURL(raw) == nil) != ok {
			t.Errorf("%s: want ok=%v", raw, ok)
		}
	}
}
