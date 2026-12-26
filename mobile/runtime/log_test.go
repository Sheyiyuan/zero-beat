package runtime

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRotatingLogWriterDefaultLimits(t *testing.T) {
	if logMaxBytes != 512*1024 {
		t.Fatalf("logMaxBytes = %d, want %d", logMaxBytes, 512*1024)
	}
	if logMaxBackups != 2 {
		t.Fatalf("logMaxBackups = %d, want 2", logMaxBackups)
	}
	if logMaxAge != 7*24*time.Hour {
		t.Fatalf("logMaxAge = %v, want 7d", logMaxAge)
	}
}

func TestRotatingLogWriterSizeRotationAndBackupCap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "logs", "core.log")
	const maxBytes int64 = 100
	const maxBackups = 2

	w, err := newRotatingLogWriterWithLimits(path, maxBytes, maxBackups, logMaxAge, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	for i := 0; i < 20; i++ {
		line := fmt.Sprintf("line-%02d: payload-1234567890-abcdef\n", i)
		n, writeErr := w.Write([]byte(line))
		if writeErr != nil || n != len(line) {
			t.Fatalf("write %d: n=%d err=%v", i, n, writeErr)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	var total int64
	for _, name := range []string{"core.log", "core.log.1", "core.log.2"} {
		info, statErr := os.Stat(filepath.Join(dir, "logs", name))
		if statErr != nil {
			t.Fatalf("expected %s to exist: %v", name, statErr)
		}
		if info.Size() == 0 || info.Size() > maxBytes {
			t.Fatalf("%s size = %d, want (0, %d]", name, info.Size(), maxBytes)
		}
		total += info.Size()
	}
	if _, err := os.Stat(filepath.Join(dir, "logs", "core.log.3")); !os.IsNotExist(err) {
		t.Fatalf("core.log.3 should not exist, err=%v", err)
	}
	if total > maxBytes*(maxBackups+1) {
		t.Fatalf("total size = %d exceeds cap %d", total, maxBytes*(maxBackups+1))
	}

	active, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(active), "line-19:") {
		t.Fatalf("active log missing newest entry: %q", string(active))
	}
}

func TestRotatingLogWriterPrunesExpiredBackupsOnOpen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(dir, "core.log")

	touch := func(name string, age time.Duration) string {
		full := filepath.Join(dir, name)
		if err := os.WriteFile(full, []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		ts := now.Add(-age)
		if err := os.Chtimes(full, ts, ts); err != nil {
			t.Fatal(err)
		}
		return full
	}

	active := touch("core.log", 10*24*time.Hour)
	freshBackup := touch("core.log.1", 3*24*time.Hour)
	expiredBackup := touch("core.log.2", 8*24*time.Hour)
	expiredExtra := touch("core.log.old", 9*24*time.Hour)
	unrelated := touch("other.log", 10*24*time.Hour)
	subDir := filepath.Join(dir, "core.log.dir")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldTS := now.Add(-10 * 24 * time.Hour)
	_ = os.Chtimes(subDir, oldTS, oldTS)

	w, err := newRotatingLogWriterWithLimits(path, logMaxBytes, logMaxBackups, logMaxAge, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	for _, gone := range []string{expiredBackup, expiredExtra} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected expired backup %s to be removed, err=%v", gone, err)
		}
	}
	for _, kept := range []string{active, freshBackup, unrelated, subDir} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected %s to be preserved, err=%v", kept, err)
		}
	}
}

func TestRotatingLogWriterRedactsSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "core.log")
	w, err := newRotatingLogWriter(path)
	if err != nil {
		t.Fatal(err)
	}

	lines := []string{
		"get https://m7.music.126.net/song.mp3?token=abc123 failed\n",
		"http://cdn.example.com/audio.flac timeout\n",
		"Cookie: MUSIC_U=secret_music_u_value; __csrf=secret_csrf_value\n",
		"Authorization: Bearer super_secret_bearer_token_999999\n",
		"cookies SESSDATA=secret_sessdata_123 bili_jct=secret_bili_jct_456 MUSIC_U=secret_mu_789\n",
		`{"token":"00112233445566778899aabbccddeeff","method":"core.hello"}` + "\n",
		"standalone Bearer another_long_bearer_secret_1234567890\n",
		"jwt eyJhbGciOiJIUzI1NiJ9.payload123456789.signature987654321\n",
		"rpc: err method=player.play dur=42ms code=-32010 cause=netease: 取流失败\n",
	}
	for _, line := range lines {
		n, writeErr := w.Write([]byte(line))
		if writeErr != nil || n != len(line) {
			t.Fatalf("write %q: n=%d err=%v", line, n, writeErr)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)

	leaks := []string{
		"m7.music.126.net",
		"cdn.example.com",
		"secret_music_u_value",
		"secret_csrf_value",
		"super_secret_bearer_token_999999",
		"secret_sessdata_123",
		"secret_bili_jct_456",
		"secret_mu_789",
		"00112233445566778899aabbccddeeff",
		"another_long_bearer_secret_1234567890",
		"eyJhbGciOiJIUzI1NiJ9",
	}
	for _, leak := range leaks {
		if strings.Contains(got, leak) {
			t.Fatalf("log leaked sensitive value %q in:\n%s", leak, got)
		}
	}
	if !strings.Contains(got, "rpc: err method=player.play dur=42ms code=-32010 cause=netease: 取流失败") {
		t.Fatalf("normal diagnostic line was altered:\n%s", got)
	}
	if !strings.Contains(got, "[url]") || !strings.Contains(got, "[redacted]") {
		t.Fatalf("expected redaction markers in:\n%s", got)
	}
}

func TestRotatingLogWriterConcurrentWritesAndCloseSafety(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "core.log")
	w, err := newRotatingLogWriterWithLimits(path, 256, 2, logMaxAge, time.Now)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				msg := fmt.Sprintf("g=%02d i=%02d https://example.com/%d MUSIC_U=sec%d\n", id, i, i, id)
				n, writeErr := w.Write([]byte(msg))
				if writeErr != nil || n != len(msg) {
					t.Errorf("concurrent write failed: n=%d err=%v", n, writeErr)
				}
			}
		}(g)
	}
	wg.Wait()

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// Double close and write-after-close must not panic or fail.
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	msg := []byte("after close\n")
	if n, err := w.Write(msg); err != nil || n != len(msg) {
		t.Fatalf("write after close: n=%d err=%v", n, err)
	}
}
