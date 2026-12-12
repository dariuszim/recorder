package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vodlabs-io/recorder/internal/recording"
	"github.com/vodlabs-io/recorder/internal/vlapi"
	"github.com/vodlabs-io/recorder/internal/vodindex"
)

func partDeleteFixture(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(root, "twitch", "example", "session")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Second)
	m := recording.Manifest{Platform: "twitch", Username: "example", SessionID: "parts", Start: start, End: start.Add(30 * time.Second), TotalBytes: 21, DurationSec: 30}
	for i, name := range []string{"vod1.mp4", "vod2.mp4", "vod3.mp4"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("payload"), 0644); err != nil {
			t.Fatal(err)
		}
		m.Files = append(m.Files, recording.ManifestFile{Name: name, Bytes: 7, DurationSec: 10, Start: start.Add(time.Duration(i) * 10 * time.Second), End: start.Add(time.Duration(i+1) * 10 * time.Second)})
	}
	if err := recording.WriteManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDeleteVODFileKeepsOtherPartsAndUpdatesManifest(t *testing.T) {
	root := t.TempDir()
	dir := partDeleteFixture(t, root)
	a := newVODTestApp(t, root)
	waitIndexed(t, a)
	if err := a.DeleteVODFile(context.Background(), dir, "vod1.mp4", vlapi.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "vod1.mp4")); !os.IsNotExist(err) {
		t.Fatalf("deleted file survived: %v", err)
	}
	for _, name := range []string{"vod2.mp4", "vod3.mp4"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != "payload" {
			t.Fatalf("other part changed: %s %v", name, err)
		}
	}
	m, err := recording.ReadManifest(dir)
	if err != nil || len(m.Files) != 2 || m.TotalBytes != 14 || m.DurationSec != 20 || !m.Start.Equal(m.Files[0].Start) {
		t.Fatalf("incorrect manifest: %+v %v", m, err)
	}
	s, ok := a.vodIndex.Find(context.Background(), dir)
	if !ok || len(s.Files) != 2 || s.TotalBytes != 14 || s.DurationSec != 20 {
		t.Fatalf("stale listing: %+v", s)
	}
	if err := a.DeleteVODFile(context.Background(), dir, "vod2.mp4", vlapi.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteVODFile(context.Background(), dir, "vod3.mp4", vlapi.DeleteOptions{}); !errors.Is(err, vlapi.ErrConflict) {
		t.Fatalf("last part: %v", err)
	}
}

func TestDeleteVODFileRejectsUnsafeTargets(t *testing.T) {
	root := t.TempDir()
	dir := partDeleteFixture(t, root)
	a := newVODTestApp(t, root)
	waitIndexed(t, a)
	for _, file := range []string{"../vod1.mp4", `..\vod1.mp4`, "vod.json", "", "/etc/passwd"} {
		if err := a.DeleteVODFile(context.Background(), dir, file, vlapi.DeleteOptions{}); err == nil {
			t.Fatalf("accepted %q", file)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside.mp4")
	os.WriteFile(outside, []byte("keep"), 0644)
	os.Remove(filepath.Join(dir, "vod1.mp4"))
	os.Symlink(outside, filepath.Join(dir, "vod1.mp4"))
	if err := a.DeleteVODFile(context.Background(), dir, "vod1.mp4", vlapi.DeleteOptions{}); err == nil {
		t.Fatal("symlink accepted")
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Fatal("outside file changed")
	}
}

func TestDeleteVODFileRefusesProtectedReadOnlyAndBusy(t *testing.T) {
	root := t.TempDir()
	dir := partDeleteFixture(t, root)
	a := newRetentionTestApp(t, root)
	waitIndexed(t, a)
	ctx := context.Background()
	on := true
	if _, err := a.MarkVODs(ctx, []string{dir}, nil, &on); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteVODFile(ctx, dir, "vod1.mp4", vlapi.DeleteOptions{IncludeProtected: true}); !errors.Is(err, vlapi.ErrConflict) {
		t.Fatalf("protected: %v", err)
	}
	off := false
	a.MarkVODs(ctx, []string{dir}, nil, &off)
	a.appCfg.Processing.ScanDirs = []string{root}
	if err := a.DeleteVODFile(ctx, dir, "vod1.mp4", vlapi.DeleteOptions{}); !errors.Is(err, vlapi.ErrConflict) {
		t.Fatalf("read-only: %v", err)
	}
	a.appCfg.Processing.ScanDirs = nil
	a.vodIndex = vodindex.New(func() []string { return []string{root} }, func(context.Context) []vodindex.ActiveWork {
		return []vodindex.ActiveWork{{BaseOutDir: dir, State: vodindex.StateProcessing}}
	}, time.Hour)
	waitIndexed(t, a)
	if err := a.DeleteVODFile(ctx, dir, "vod1.mp4", vlapi.DeleteOptions{}); !errors.Is(err, vlapi.ErrConflict) {
		t.Fatalf("busy: %v", err)
	}
}
