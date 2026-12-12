package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vodlabs-io/recorder/internal/processing"
	"github.com/vodlabs-io/recorder/internal/recording"
	"github.com/vodlabs-io/recorder/internal/vlapi"
	"github.com/vodlabs-io/recorder/internal/vodindex"
)

// DeleteVODFile removes exactly one indexed output, retaining the session and
// its other parts. A manifest write failure restores the original file.
func (a *App) DeleteVODFile(ctx context.Context, dir, file string, opts vlapi.DeleteOptions) error {
	a.vodEditMu.Lock()
	defer a.vodEditMu.Unlock()
	if file == "" || file != filepath.Base(file) || strings.ContainsAny(file, `/\`) || file == "." || file == ".." {
		return fmt.Errorf("%w: invalid recording file", vlapi.ErrNotFound)
	}
	s, ok := a.vodIndex.Find(ctx, dir)
	if !ok {
		return fmt.Errorf("%w: recording not found", vlapi.ErrNotFound)
	}
	if a.isReadOnlyVODRoot(s.Root) {
		return fmt.Errorf("%w: scan folder is read-only", vlapi.ErrConflict)
	}
	if s.State != vodindex.StateReady {
		return fmt.Errorf("%w: recording is busy", vlapi.ErrConflict)
	}
	for _, w := range a.vodActiveWork(ctx) {
		if filepath.Clean(w.BaseOutDir) == filepath.Clean(s.Dir) {
			return fmt.Errorf("%w: recording is busy", vlapi.ErrConflict)
		}
	}
	if len(a.decorateVODs([]vodindex.VOD{s})[0].ProtectedBy) > 0 {
		return fmt.Errorf("%w: remove recording protection before deleting a part", vlapi.ErrConflict)
	}
	found := false
	for _, f := range s.Files {
		if f.Name == file {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("%w: file is not listed in this recording", vlapi.ErrNotFound)
	}
	if len(s.Files) < 2 {
		return fmt.Errorf("%w: this is the only file; delete the recording instead", vlapi.ErrConflict)
	}
	path := filepath.Join(s.Dir, file)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%w: recording file is missing or not a regular file", vlapi.ErrNotFound)
	}
	m, err := recording.ReadManifest(s.Dir)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("read recording manifest: %w", err)
		}
		m = recording.Manifest{Platform: s.Platform, Username: s.Username, SessionID: s.SessionID, Start: s.Start, End: s.End}
	}
	m.Files = nil
	m.TotalBytes, m.DurationSec = 0, 0
	var first, last time.Time
	for _, f := range s.Files {
		if f.Name == file {
			continue
		}
		m.Files = append(m.Files, recording.ManifestFile{Name: f.Name, Bytes: f.Bytes, Start: f.Start, End: f.End, DurationSec: f.DurationSec, VideoCodec: f.VideoCodec})
		m.TotalBytes += f.Bytes
		m.DurationSec += f.DurationSec
		if !f.Start.IsZero() && (first.IsZero() || f.Start.Before(first)) {
			first = f.Start
		}
		if f.End.After(last) {
			last = f.End
		}
	}
	if !first.IsZero() {
		m.Start = first
	}
	if !last.IsZero() {
		m.End = last
	}
	trash := filepath.Join(s.Root, vodTrashDirName)
	if err := os.MkdirAll(trash, 0755); err != nil {
		return err
	}
	staged := filepath.Join(trash, fmt.Sprintf("part-%d-%s", time.Now().UnixNano(), file))
	if err := os.Rename(path, staged); err != nil {
		return fmt.Errorf("remove recording part: %w", err)
	}
	if err := recording.WriteManifest(s.Dir, m); err != nil {
		if restoreErr := os.Rename(staged, path); restoreErr != nil {
			return fmt.Errorf("manifest update failed: %v; restore failed: %w", err, restoreErr)
		}
		return err
	}
	if err := os.Remove(staged); err != nil {
		// Like whole-VOD deletion, startup's trash sweep finishes a refused erase.
		a.log.Warn("Part removed from archive; erase will be retried on restart", "path", staged, "error", err)
	}
	for _, f := range s.Files {
		_ = a.thumbCache.Delete(thumbCacheKey(s), f.Name)
	}
	processing.RemovePreviews(s.Dir, file)
	a.vodIndex.Learn(s.Dir)
	a.log.Info("Deleted recording part", "dir", s.Dir, "file", file, "source", opts.Source)
	return nil
}
