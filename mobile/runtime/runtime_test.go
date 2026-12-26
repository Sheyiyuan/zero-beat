package runtime

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/mobile/rpc"
)

func TestStartRejectsInvalidConfig(t *testing.T) {
	for _, raw := range []string{
		`{`,
		`{"platform":""}`,
		`{"data_dir":"","platform":"android","lock":false}`,
		`{"data_dir":"   ","platform":"android","lock":false}`,
	} {
		var body map[string]any
		if err := json.Unmarshal([]byte(Start(raw)), &body); err != nil {
			t.Fatal(err)
		}
		if body["ok"] != false || body["code"] != "invalid_config" {
			t.Fatalf("%s -> %#v", raw, body)
		}
	}
	Stop()
	Stop()
}

func TestStartJSONShape(t *testing.T) {
	dir := t.TempDir()
	raw := Start(`{"data_dir":"` + dir + `","platform":"linux","lock":false}`)
	t.Cleanup(Stop)
	var body map[string]any
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(raw, err)
	}
	if body["ok"] != true {
		t.Fatalf("start failed: %s", raw)
	}
	if int(body["api"].(float64)) != rpc.APIVersion || int(body["repo"].(float64)) != rpc.RepoVersion || body["version"] != rpc.GUIVersion {
		t.Fatalf("%s", raw)
	}
	token, _ := body["token"].(string)
	if len(token) != 32 || strings.Trim(token, "0123456789abcdef") != "" {
		t.Fatalf("token %q", token)
	}
	again := Start(`{"data_dir":"` + dir + `","platform":"linux","lock":false}`)
	var second map[string]any
	if err := json.Unmarshal([]byte(again), &second); err != nil {
		t.Fatal(err)
	}
	if second["ok"] != false || second["code"] != "already_running" {
		t.Fatalf("second start: %s", again)
	}
}

func TestLinuxDefaultsToNoExclusiveLock(t *testing.T) {
	dir := t.TempDir()
	raw := Start(`{"data_dir":"` + dir + `","platform":"linux"}`)
	t.Cleanup(Stop)
	var body map[string]any
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(raw, err)
	}
	if body["ok"] != true {
		t.Fatalf("linux default start failed: %s", raw)
	}
}

func TestStartInstallsAndRestoresRotatingLogger(t *testing.T) {
	prevOut := log.Writer()
	prevFlags := log.Flags()
	var sentinel bytes.Buffer
	log.SetOutput(&sentinel)
	log.SetFlags(log.Ldate)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})

	dir := t.TempDir()
	raw := Start(`{"data_dir":"` + dir + `","platform":"linux","lock":false}`)
	var body map[string]any
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(raw, err)
	}
	if body["ok"] != true {
		t.Fatalf("start failed: %s", raw)
	}
	if _, ok := log.Writer().(*rotatingLogWriter); !ok {
		Stop()
		t.Fatalf("expected rotatingLogWriter after session.Open, got %T", log.Writer())
	}

	log.Printf("probe MUSIC_U=supersecret123 https://secret.example/audio.mp3")
	Stop()

	if log.Writer() != &sentinel {
		t.Fatalf("Stop did not restore previous log writer: got %T", log.Writer())
	}
	if log.Flags() != log.Ldate {
		t.Fatalf("Stop did not restore previous log flags: got %d", log.Flags())
	}

	content, err := os.ReadFile(filepath.Join(dir, "logs", "core.log"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(content)
	wantStart := "runtime: start platform=linux core=" + session.CoreVersion + " gui=" + rpc.GUIVersion
	if !strings.Contains(got, wantStart) {
		t.Fatalf("missing start marker %q in:\n%s", wantStart, got)
	}
	if !strings.Contains(got, "probe MUSIC_U=[redacted] [url]") {
		t.Fatalf("missing redacted probe line in:\n%s", got)
	}
	if !strings.Contains(got, "runtime: stop") {
		t.Fatalf("missing stop marker in:\n%s", got)
	}
	if strings.Contains(got, "supersecret123") || strings.Contains(got, "secret.example") {
		t.Fatalf("core.log leaked secret:\n%s", got)
	}
}
