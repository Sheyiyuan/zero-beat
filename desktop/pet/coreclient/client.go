package coreclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// ErrOffline indicates that the Zero Core Unix socket is unavailable or not running.
var ErrOffline = errors.New("zero core daemon is not running")

// ErrMethodNotFound indicates that the running Zero Core Daemon returned JSON-RPC -32601.
var ErrMethodNotFound = errors.New("zero core rpc method not found")

// DefaultSocketPath returns ~/.config/zero-beat/control.sock.
func DefaultSocketPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join("/tmp", "zero-beat", "control.sock")
	}
	return filepath.Join(home, ".config", "zero-beat", "control.sock")
}

// Client communicates with Zero Core Daemon over its newline-delimited JSON-RPC 2.0 Unix socket.
type Client struct {
	socketPath string
	timeout    time.Duration
	reqID      atomic.Int64
}

// New creates a Zero Core Unix socket client. Empty socketPath uses DefaultSocketPath().
func New(socketPath string) *Client {
	if strings.TrimSpace(socketPath) == "" {
		socketPath = DefaultSocketPath()
	}
	return &Client{
		socketPath: socketPath,
		timeout:    2500 * time.Millisecond,
	}
}

// SocketPath returns the Unix socket path configured for this client.
func (c *Client) SocketPath() string { return c.socketPath }

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

func (e *rpcError) Is(target error) bool {
	return target == ErrMethodNotFound && e != nil && e.Code == -32601
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Call executes one JSON-RPC 2.0 method against Zero Core and decodes the result into out (if non-nil).
func (c *Client) Call(ctx context.Context, method string, params any, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := c.timeout
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem > 0 && rem < timeout {
			timeout = rem
		}
	}

	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "unix", c.socketPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
			return ErrOffline
		}
		return fmt.Errorf("coreclient: dial %s: %w", c.socketPath, err)
	}
	defer conn.Close()

	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	_ = conn.SetDeadline(time.Now().Add(timeout))
	id := c.reqID.Add(1)
	req := rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
			return ErrOffline
		}
		return fmt.Errorf("coreclient: send %s: %w", method, err)
	}

	var resp rpcResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
			return ErrOffline
		}
		return fmt.Errorf("coreclient: read %s: %w", method, err)
	}
	if resp.Error != nil {
		return resp.Error
	}
	if out != nil && len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, out); err != nil {
			return fmt.Errorf("coreclient: decode %s: %w", method, err)
		}
	}
	return nil
}

// CoreInfo queries `core.info`.
func (c *Client) CoreInfo(ctx context.Context) (CoreInfo, error) {
	var info CoreInfo
	err := c.Call(ctx, "core.info", nil, &info)
	return info, err
}

// PlayerState queries `player.state`.
func (c *Client) PlayerState(ctx context.Context) (PlayerState, error) {
	var st PlayerState
	err := c.Call(ctx, "player.state", nil, &st)
	return st, err
}

// Lyrics queries `lyrics.get` (returning structured synced lines and saved offset_ms),
// falling back to legacy `library.lyrics.get` when connected to an older daemon.
func (c *Client) Lyrics(ctx context.Context, songID string) (LyricsResult, error) {
	var res LyricsResult
	err := c.Call(ctx, "lyrics.get", map[string]any{
		"song_id": songID,
	}, &res)
	if err == nil {
		return res, nil
	}
	if !errors.Is(err, ErrMethodNotFound) {
		return res, err
	}
	err = c.Call(ctx, "library.lyrics.get", map[string]any{
		"song_id": songID,
		"format":  "synced",
		"fetch":   false,
	}, &res)
	return res, err
}

// Tags queries `library.tags.get`.
func (c *Client) Tags(ctx context.Context, songID string) (TagsResult, error) {
	var res TagsResult
	err := c.Call(ctx, "library.tags.get", map[string]any{
		"song_id": songID,
	}, &res)
	return res, err
}

// Toggle sends `player.toggle`.
func (c *Client) Toggle(ctx context.Context) error {
	return c.Call(ctx, "player.toggle", nil, nil)
}

// Next sends `player.next`.
func (c *Client) Next(ctx context.Context) error {
	return c.Call(ctx, "player.next", nil, nil)
}

// Prev sends `player.prev`.
func (c *Client) Prev(ctx context.Context) error {
	return c.Call(ctx, "player.prev", nil, nil)
}

// SetVolume sends `player.volume` with volume clamped to [0, 1].
func (c *Client) SetVolume(ctx context.Context, vol float64) error {
	if vol < 0 {
		vol = 0
	} else if vol > 1 {
		vol = 1
	}
	return c.Call(ctx, "player.volume", map[string]any{"volume": vol}, nil)
}

// SetMode sends `player.mode` ("ordered", "list_loop", "loop_one", "shuffle").
func (c *Client) SetMode(ctx context.Context, mode string) error {
	return c.Call(ctx, "player.mode", map[string]any{"mode": mode}, nil)
}

// Seek sends `player.seek` with an absolute playback position in milliseconds.
func (c *Client) Seek(ctx context.Context, positionMS int64) error {
	if positionMS < 0 {
		positionMS = 0
	}
	return c.Call(ctx, "player.seek", map[string]any{"position_ms": positionMS}, nil)
}

// Settings queries `settings.get` (volume, muted, global comp_db, per-song song_comp_db,
// and track-change notification channels). Missing notification fields from older daemons
// safely default to DesktopNotifications=false, NotifySound=false, NotifyPetBubble=true,
// NotifyMusicCard=true.
func (c *Client) Settings(ctx context.Context) (SettingsState, error) {
	var raw struct {
		Volume               float64 `json:"volume"`
		Muted                bool    `json:"muted"`
		CompDB               float64 `json:"comp_db"`
		SongCompDB           float64 `json:"song_comp_db"`
		DesktopNotifications *bool   `json:"desktop_notifications"`
		NotifySound          *bool   `json:"notify_sound"`
		NotifyPetBubble      *bool   `json:"notify_pet_bubble"`
		NotifyMusicCard      *bool   `json:"notify_music_card"`
	}
	err := c.Call(ctx, "settings.get", nil, &raw)
	st := SettingsState{
		Volume:          raw.Volume,
		Muted:           raw.Muted,
		CompDB:          raw.CompDB,
		SongCompDB:      raw.SongCompDB,
		NotifyPetBubble: true,
		NotifyMusicCard: true,
	}
	if raw.DesktopNotifications != nil {
		st.DesktopNotifications = *raw.DesktopNotifications
	}
	if raw.NotifySound != nil {
		st.NotifySound = *raw.NotifySound
	}
	if raw.NotifyPetBubble != nil {
		st.NotifyPetBubble = *raw.NotifyPetBubble
	}
	if raw.NotifyMusicCard != nil {
		st.NotifyMusicCard = *raw.NotifyMusicCard
	}
	return st, err
}

// SetSetting sends `settings.set` for a playback setting key/value pair
// (e.g. "muted", "comp_db", "song_comp_db").
func (c *Client) SetSetting(ctx context.Context, key string, value any) error {
	return c.Call(ctx, "settings.set", map[string]any{
		"key":   key,
		"value": value,
	}, nil)
}

// SetSettingBool sends `settings.set` for a boolean setting key
// (e.g. "desktop_notifications", "notify_sound", "notify_pet_bubble", "notify_music_card").
func (c *Client) SetSettingBool(ctx context.Context, key string, value bool) error {
	return c.SetSetting(ctx, key, value)
}

// LikeStatus queries `player.like_status` for the currently playing track.
func (c *Client) LikeStatus(ctx context.Context) (LikeStatus, error) {
	var st LikeStatus
	err := c.Call(ctx, "player.like_status", nil, &st)
	return st, err
}

// SetLike sends `player.like` for the currently playing track.
func (c *Client) SetLike(ctx context.Context, like bool) error {
	return c.Call(ctx, "player.like", map[string]any{"like": like}, nil)
}

// FMTrash sends `player.fm_trash` to dislike and skip the current personal FM track.
func (c *Client) FMTrash(ctx context.Context) error {
	return c.Call(ctx, "player.fm_trash", map[string]any{}, nil)
}

// Shutdown sends `core.shutdown`.
func (c *Client) Shutdown(ctx context.Context) error {
	return c.Call(ctx, "core.shutdown", nil, nil)
}

// HoldTrayLease acquires a persistent `core.tray.acquire` lease over the Unix socket
// and holds the connection open until ctx is canceled, the daemon disconnects (EOF),
// or an error occurs.
func (c *Client) HoldTrayLease(ctx context.Context, owner string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	dialTimeout := c.timeout
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem > 0 && rem < dialTimeout {
			dialTimeout = rem
		}
	}

	dialer := net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "unix", c.socketPath)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
			return ErrOffline
		}
		return fmt.Errorf("coreclient: dial %s: %w", c.socketPath, err)
	}
	defer conn.Close()

	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	_ = conn.SetDeadline(time.Now().Add(c.timeout))
	params := map[string]any{}
	if owner = strings.TrimSpace(owner); owner != "" {
		params["owner"] = owner
	}
	req := rpcRequest{
		JSONRPC: "2.0",
		ID:      c.reqID.Add(1),
		Method:  "core.tray.acquire",
		Params:  params,
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("coreclient: send core.tray.acquire: %w", err)
	}

	var resp rpcResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
			return ErrOffline
		}
		return fmt.Errorf("coreclient: read core.tray.acquire: %w", err)
	}
	if resp.Error != nil {
		return resp.Error
	}
	var ack struct {
		Acquired     bool `json:"acquired"`
		ActiveLeases int  `json:"active_leases"`
	}
	if len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, &ack); err != nil {
			return fmt.Errorf("coreclient: decode core.tray.acquire: %w", err)
		}
	}
	if !ack.Acquired {
		return errors.New("coreclient: core.tray.acquire was not granted")
	}

	_ = conn.SetDeadline(time.Time{})
	var buf [64]byte
	for {
		if _, err := conn.Read(buf[:]); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
	}
}

// SubscribeEvents opens a persistent `events.subscribe` stream on the Unix socket and invokes
// onBatch for the initial batch and every pushed `events.batch` notification until ctx is
// canceled, the daemon disconnects, or an error occurs.
func (c *Client) SubscribeEvents(ctx context.Context, after string, onBatch func(EventBatch)) error {
	if ctx == nil {
		ctx = context.Background()
	}
	dialTimeout := c.timeout
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem > 0 && rem < dialTimeout {
			dialTimeout = rem
		}
	}

	dialer := net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "unix", c.socketPath)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
			return ErrOffline
		}
		return fmt.Errorf("coreclient: dial %s: %w", c.socketPath, err)
	}
	defer conn.Close()

	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	_ = conn.SetDeadline(time.Now().Add(c.timeout))
	req := rpcRequest{
		JSONRPC: "2.0",
		ID:      c.reqID.Add(1),
		Method:  "events.subscribe",
		Params:  map[string]any{"after": after},
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
			return ErrOffline
		}
		return fmt.Errorf("coreclient: send events.subscribe: %w", err)
	}

	dec := json.NewDecoder(conn)
	var resp rpcResponse
	if err := dec.Decode(&resp); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
			return ErrOffline
		}
		return fmt.Errorf("coreclient: read events.subscribe: %w", err)
	}
	if resp.Error != nil {
		return resp.Error
	}
	if len(resp.Result) > 0 && onBatch != nil {
		var initial EventBatch
		if err := json.Unmarshal(resp.Result, &initial); err == nil {
			onBatch(initial)
		}
	}

	_ = conn.SetDeadline(time.Time{})
	for {
		var note struct {
			Method string     `json:"method"`
			Params EventBatch `json:"params"`
		}
		if err := dec.Decode(&note); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
				return ErrOffline
			}
			return fmt.Errorf("coreclient: read events.batch: %w", err)
		}
		if onBatch != nil {
			onBatch(note.Params)
		}
	}
}

// resolveZeroBinary prefers a sibling `zero` binary next to the current executable
// (e.g. `./bin/zero` next to `./bin/zero-pet`, or bundled installs) before falling back to PATH.
func resolveZeroBinary() (string, error) {
	if exe, err := os.Executable(); err == nil && exe != "" {
		if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil && resolved != "" {
			exe = resolved
		}
		cand := filepath.Join(filepath.Dir(exe), "zero")
		if info, serr := os.Stat(cand); serr == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return cand, nil
		}
	}
	return exec.LookPath("zero")
}

// StartDaemon starts `zero daemon` in a detached session.
func StartDaemon() error {
	bin, err := resolveZeroBinary()
	if err != nil {
		return fmt.Errorf("coreclient: zero binary not found next to zero-pet or in PATH: %w", err)
	}
	cmd := exec.Command(bin, "daemon")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("coreclient: start zero daemon: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// StopDaemon requests core shutdown and waits for the socket to go offline.
func (c *Client) StopDaemon(ctx context.Context) error {
	if err := c.Shutdown(ctx); err != nil && !errors.Is(err, ErrOffline) {
		return err
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := c.CoreInfo(ctx); errors.Is(err, ErrOffline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(120 * time.Millisecond):
		}
	}
	return nil
}

// RestartDaemon stops Zero Core (if running), waits until offline, and starts it again.
func (c *Client) RestartDaemon(ctx context.Context) error {
	_ = c.StopDaemon(ctx)
	return StartDaemon()
}

// OpenTUI launches Zero Beat TUI in Kitty (with fallback to $TERMINAL or xdg-terminal-exec).
func OpenTUI() error {
	zeroBin, err := resolveZeroBinary()
	if err != nil {
		zeroBin = "zero"
	}

	var cmd *exec.Cmd
	term := strings.TrimSpace(os.Getenv("TERMINAL"))
	switch {
	case hasBinary("kitty"):
		cmd = exec.Command("kitty", "--title", "Zero Beat", zeroBin)
	case term != "" && hasBinary(term):
		cmd = exec.Command(term, "-e", zeroBin)
	case hasBinary("xdg-terminal-exec"):
		cmd = exec.Command("xdg-terminal-exec", zeroBin)
	default:
		return errors.New("coreclient: no terminal emulator found (tried kitty, $TERMINAL, xdg-terminal-exec)")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("coreclient: launch TUI: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func hasBinary(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
