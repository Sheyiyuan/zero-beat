package runtime

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sheyiyuan/zero-beat/mobile/rpc"
)

const (
	logMaxBytes     int64 = 512 * 1024
	logMaxBackups         = 2
	logMaxAge             = 7 * 24 * time.Hour
	logMaxEntrySize       = 1024
)

var _ io.WriteCloser = (*rotatingLogWriter)(nil)

// rotatingLogWriter persists redacted log output with hard per-file size,
// backup count, and backup age limits.
type rotatingLogWriter struct {
	mu         sync.Mutex
	path       string
	maxBytes   int64
	maxBackups int
	maxAge     time.Duration
	now        func() time.Time
	file       *os.File
	size       int64
	closed     bool
}

func newRotatingLogWriter(path string) (*rotatingLogWriter, error) {
	return newRotatingLogWriterWithLimits(path, logMaxBytes, logMaxBackups, logMaxAge, time.Now)
}

func newRotatingLogWriterWithLimits(
	path string,
	maxBytes int64,
	maxBackups int,
	maxAge time.Duration,
	now func() time.Time,
) (*rotatingLogWriter, error) {
	if now == nil {
		now = time.Now
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	pruneExpiredBackups(path, maxAge, now())
	w := &rotatingLogWriter{
		path:       path,
		maxBytes:   maxBytes,
		maxBackups: maxBackups,
		maxAge:     maxAge,
		now:        now,
	}
	if err := w.openFileLocked(false); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotatingLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return len(p), nil
	}
	redacted := rpc.Redact(string(p))
	if len(redacted) > logMaxEntrySize {
		cut := logMaxEntrySize
		for cut > 0 && !utf8.RuneStart(redacted[cut]) {
			cut--
		}
		redacted = strings.TrimRight(redacted[:cut], "\r\n") + "…\n"
	}
	out := []byte(redacted)
	if w.maxBytes > 0 && w.size > 0 && w.size+int64(len(out)) > w.maxBytes {
		w.rotateLocked()
	}
	if w.file == nil {
		if err := w.openFileLocked(false); err != nil {
			return len(p), nil
		}
	}
	n, err := w.file.Write(out)
	if n > 0 {
		w.size += int64(n)
	}
	if err != nil {
		_ = w.file.Close()
		w.file = nil
		w.size = 0
		return len(p), nil
	}
	return len(p), nil
}

func (w *rotatingLogWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func (w *rotatingLogWriter) openFileLocked(truncate bool) error {
	flags := os.O_CREATE | os.O_WRONLY
	if truncate {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_APPEND
	}
	f, err := os.OpenFile(w.path, flags, 0o600)
	if err != nil {
		return err
	}
	var size int64
	if !truncate {
		if info, statErr := f.Stat(); statErr == nil {
			size = info.Size()
		}
	}
	w.file = f
	w.size = size
	return nil
}

func (w *rotatingLogWriter) rotateLocked() {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	w.size = 0
	if w.maxBackups <= 0 {
		_ = os.Remove(w.path)
		_ = w.openFileLocked(true)
		return
	}
	_ = os.Remove(backupPath(w.path, w.maxBackups))
	for i := w.maxBackups - 1; i >= 1; i-- {
		_ = os.Rename(backupPath(w.path, i), backupPath(w.path, i+1))
	}
	_ = os.Rename(w.path, backupPath(w.path, 1))
	_ = w.openFileLocked(true)
}

func backupPath(path string, index int) string {
	return fmt.Sprintf("%s.%d", path, index)
}

func pruneExpiredBackups(path string, maxAge time.Duration, now time.Time) {
	if maxAge <= 0 {
		return
	}
	dir := filepath.Dir(path)
	prefix := filepath.Base(path) + "."
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := now.Add(-maxAge)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}
