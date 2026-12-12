//go:build linux

package localplatform

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vodlabs-io/recorder/internal/streamer"
)

func TestCookieRunnerUsesWritableAnonymousMemory(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
set -eu
[ "$1" = "--cookies" ]
[ "$2" = "/proc/self/fd/3" ]
case "$(readlink "$2")" in *memfd:recorder-cookies*) ;; *) exit 20;; esac
grep -q 'dummy-session' "$2"
printf '# Netscape HTTP Cookie File\n' > "$2"
printf '{"is_live":false}\n'
`
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	out, stderr, err := runWithCookies(context.Background(), []byte("# Netscape HTTP Cookie File\nchaturbate.com\tFALSE\t/\tTRUE\t0\tsessionid\tdummy-session\n"), "--ignore-config")
	if err != nil {
		t.Fatalf("runner: %v, stderr: %s", err, stderr)
	}
	if !strings.Contains(string(out), `"is_live":false`) {
		t.Fatalf("unexpected output: %s", out)
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 1 {
		t.Fatal("cookie runner wrote a plaintext disk file")
	}
}

// Enabled for the container QA run with the pinned standalone yt-dlp mounted.
// A local info JSON is simulated; no platform or CDN request is made.
func TestBundledYTDLPReadsMemoryCookies(t *testing.T) {
	if os.Getenv("VLREC_TEST_REAL_YTDLP") != "1" {
		t.Skip("requires the pinned standalone yt-dlp")
	}
	raw, err := os.ReadFile("testdata/chaturbate-live.json")
	if err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(t.TempDir(), "recording.json")
	raw = bytes.ReplaceAll(raw, []byte("https://edge.example/live/example.m3u8"), []byte("https://chaturbate.com/live/example.m3u8"))
	if err := os.WriteFile(fixture, raw, 0600); err != nil {
		t.Fatal(err)
	}
	out, _, err := runWithCookies(context.Background(), []byte("# Netscape HTTP Cookie File\nchaturbate.com\tFALSE\t/\tTRUE\t0\tsessionid\tdummy-memory-cookie\n"),
		"--ignore-config", "--no-cache-dir", "--no-remote-components", "--simulate", "--skip-download", "--no-check-formats", "--dump-single-json", "--load-info-json", fixture)
	if err != nil {
		t.Fatalf("bundled extractor could not read/save the memory jar: %v", err)
	}
	if !bytes.Contains(out, []byte("dummy-memory-cookie")) {
		t.Fatal("fixture did not exercise the domain-scoped cookie jar")
	}
	state, err := decode(streamer.StreamerKey{Platform: "chaturbate", Username: "example"}, out)
	if err != nil {
		t.Fatal(err)
	}
	serialized, _ := json.Marshal(state)
	if bytes.Contains(serialized, []byte("dummy-memory-cookie")) {
		t.Fatal("extractor cookie leaked into published state")
	}
}
