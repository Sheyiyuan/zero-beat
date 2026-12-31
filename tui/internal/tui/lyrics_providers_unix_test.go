//go:build unix

package tui

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
)

func TestLyricsProvidersRPC(t *testing.T) {
	dir := t.TempDir()
	listener, err := net.Listen("unix", control.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var request struct{ Method string }
		if err := json.NewDecoder(conn).Decode(&request); err != nil || request.Method != "lyrics.providers" {
			return
		}
		_, _ = io.WriteString(conn, `{"jsonrpc":"2.0","id":1,"result":{"providers":[
			{"id":"words","name":"Word timing","mark":"W","kind":"plugin","supports_search":true,"supports_word_sync":true},
			{"id":"manual","name":"Manual","kind":"plugin","supports_search":false}
		]}}`)
	}()
	client := NewDaemonClient(dir)
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	providers, err := client.LyricsProviders(ctx)
	want := lyrics.ProviderInfo{ID: "words", Name: "Word timing", Mark: "W", Kind: "plugin", SupportsSearch: true, SupportsWordSync: true}
	if err != nil || len(providers) != 2 || providers[0] != want || providers[1].ID != "manual" || providers[1].SupportsSearch {
		t.Fatalf("lyrics.providers = %+v, %v", providers, err)
	}
}
