//go:build linux

package localplatform

import (
	"context"
	"os"
	"os/exec"

	"golang.org/x/sys/unix"
)

// runWithCookies gives yt-dlp a writable memory-backed cookie jar. Its normal
// cookie save at exit updates anonymous RAM, never a plaintext disk file.
func runWithCookies(ctx context.Context, jar []byte, args ...string) ([]byte, []byte, error) {
	fd, err := unix.MemfdCreate("recorder-cookies", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), "recorder-cookies")
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return nil, nil, err
	}
	if _, err = f.Write(jar); err != nil {
		return nil, nil, err
	}
	if _, err = f.Seek(0, 0); err != nil {
		return nil, nil, err
	}
	cmd := exec.CommandContext(ctx, "yt-dlp", append([]string{"--cookies", "/proc/self/fd/3"}, args...)...)
	cmd.ExtraFiles = []*os.File{f}
	var out, stderr limitedBuffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err = cmd.Run()
	return out.Bytes(), stderr.Bytes(), err
}
