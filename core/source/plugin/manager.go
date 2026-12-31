package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
)

var ErrInvalidParams = errors.New("invalid plugin parameters")

type LyricRegistrar interface {
	RegisterLyricProvider(lyrics.Provider) error
	UnregisterLyricProvider(id string) bool
}

type AccountLoader interface {
	LoadAccount(source string) ([]byte, error)
}

type ManagerOptions struct {
	Dir                  string
	Sources              *source.Registry
	App                  LyricRegistrar
	Store                AccountLoader
	MaxVMs               int
	HTTPClient           *http.Client // Custom transports are only used in loopback tests.
	AllowLoopbackForTest bool
}

type PluginStatus struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Kind        string    `json:"kind"`
	Author      string    `json:"author"`
	Description string    `json:"description"`
	Path        string    `json:"path"`
	Enabled     bool      `json:"enabled"`
	SourceURL   string    `json:"source_url,omitempty"`
	InstalledAt time.Time `json:"installed_at"`
	Error       string    `json:"error,omitempty"`
}

type installation struct {
	File        string    `json:"file"`
	Enabled     bool      `json:"enabled"`
	SourceURL   string    `json:"source_url,omitempty"`
	InstalledAt time.Time `json:"installed_at"`
}

type entry struct {
	status PluginStatus
	path   string // relative to ManagerOptions.Dir, never supplied by state.json
	pool   *vmPool
}

// Management operations are serialized. A running source call never needs
// this lock and retains its original VM pool across reloads and removals.
type Manager struct {
	mu      sync.Mutex
	opts    ManagerOptions
	state   map[string]installation
	plugins map[string]*entry
	broken  []PluginStatus
}

func NewManager(opts ManagerOptions) *Manager {
	return &Manager{opts: opts, plugins: make(map[string]*entry)}
}

func (m *Manager) open() (*os.Root, error) {
	if m.opts.Dir == "" {
		return nil, errors.New("missing plugins directory")
	}
	if err := os.MkdirAll(m.opts.Dir, 0700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(m.opts.Dir)
	if err != nil {
		return nil, err
	}
	if m.state == nil {
		state := make(map[string]installation)
		raw, err := root.ReadFile("state.json")
		if err == nil {
			err = json.Unmarshal(raw, &state)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			root.Close()
			return nil, fmt.Errorf("plugin state: %w", err)
		}
		if state == nil {
			state = make(map[string]installation)
		}
		m.state = state
	}
	return root, nil
}

func readFile(root *os.Root, path string) ([]byte, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxScriptSize+1))
	if len(data) > maxScriptSize {
		return nil, fmt.Errorf("%s exceeds 2 MiB", path)
	}
	return data, err
}

func writeFile(root *os.Root, path string, data []byte) error {
	f, err := os.CreateTemp(root.Name(), ".plugin-*")
	if err != nil {
		return err
	}
	tmp := filepath.Base(f.Name())
	defer root.Remove(tmp)
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(tmp, path)
}

func (m *Manager) save(root *os.Root, state map[string]installation) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if err = writeFile(root, "state.json", data); err != nil {
		return err
	}
	m.state = state
	return nil
}

func (m *Manager) prepare(ctx context.Context, path string, code []byte) (*entry, error) {
	pool, err := compile(ctx, path, code, m.opts)
	if err != nil {
		return nil, err
	}
	manifest := pool.manifest
	record, ok := m.state[manifest.ID]
	if !ok {
		record = installation{Enabled: true, InstalledAt: time.Now().UTC()}
	}
	return &entry{path: path, pool: pool, status: PluginStatus{
		ID: manifest.ID, Name: manifest.Name, Kind: manifest.Kind, Version: manifest.Version, Author: manifest.Author, Description: manifest.Description,
		Path: filepath.Join(m.opts.Dir, path), Enabled: record.Enabled, SourceURL: record.SourceURL, InstalledAt: record.InstalledAt,
	}}, nil
}

func (m *Manager) load(ctx context.Context, root *os.Root, path string) (*entry, error) {
	code, err := readFile(root, path)
	if err != nil {
		return nil, err
	}
	e, err := m.prepare(ctx, path, code)
	if err != nil {
		return nil, err
	}
	if dir := filepath.Dir(path); dir != "." {
		if e.status.ID != dir {
			return nil, fmt.Errorf("bundle %q does not match plugin id %q", dir, e.status.ID)
		}
		icon, err := readFile(root, filepath.Join(dir, "icon.svg"))
		if err == nil {
			e.pool.manifest.Brand.IconSVG = string(icon)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return e, nil
}

func (m *Manager) activate(e *entry) error {
	id := e.status.ID
	if e.status.Kind == kindLyrics {
		if m.opts.App == nil {
			return errors.New("no lyric registrar")
		}
		return m.opts.App.RegisterLyricProvider(&PluginLyricProvider{pool: e.pool})
	}
	reg := m.opts.Sources
	if reg == nil {
		return errors.New("no source registry")
	}
	current := reg.Get(source.ID(id))
	old := m.plugins[id]
	active, _ := current.(*PluginSource)
	if current != nil && (active == nil || old == nil || old.pool != active.pool) {
		return fmt.Errorf("source id %q already in use", id)
	}
	src := &PluginSource{pool: e.pool}
	if active != nil {
		m.flush(active, false)
		e.pool.state.account = active.pool.state.account
	} else if m.opts.Store != nil {
		if raw, err := m.opts.Store.LoadAccount(id); err == nil && len(raw) > 0 {
			var cookies map[string]string
			if err = json.Unmarshal(raw, &cookies); err != nil {
				log.Printf("plugin %s: ignoring invalid stored account: %v", id, err)
			} else {
				// The pool has not been published yet. Hydration is not a mutation.
				maps.Copy(e.pool.state.account.session, cookies)
			}
		}
	}
	reg.Register(src)
	return nil
}

func (m *Manager) flush(src *PluginSource, detach bool) {
	if _, err := src.flushSession(m.opts.Store, detach); err != nil {
		log.Printf("plugin %s: saving session: %v", src.ID(), err)
	}
}

func (m *Manager) deactivate(e *entry) {
	if e == nil || !e.status.Enabled || e.pool == nil {
		return
	}
	defer e.pool.retire()
	if e.status.Kind == kindLyrics {
		m.opts.App.UnregisterLyricProvider(e.status.ID)
		return
	}
	id := source.ID(e.status.ID)
	if current, ok := m.opts.Sources.Get(id).(*PluginSource); ok && current.pool == e.pool {
		m.flush(current, true)
		m.opts.Sources.Unregister(id)
	}
}

func (e *entry) record() installation {
	return installation{File: e.path, Enabled: e.status.Enabled, SourceURL: e.status.SourceURL, InstalledAt: e.status.InstalledAt}
}

// Swap only after validation. Failed reloads keep the previous version live.
func (m *Manager) publish(e *entry) error {
	old := m.plugins[e.status.ID]
	if old != nil && old.status.Kind != "" && old.status.Kind != e.status.Kind {
		return errors.New("cannot change plugin kind on reload")
	}
	if e.status.Enabled {
		if err := m.activate(e); err != nil {
			return err
		}
		if old != nil {
			old.pool.retire()
		}
	} else {
		m.deactivate(old)
		if old == nil || e.pool != old.pool {
			e.pool.retire()
		}
		e.pool = nil
	}
	m.plugins[e.status.ID] = e
	return nil
}

// Close detaches live providers without changing their installation state.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.plugins {
		m.deactivate(e)
	}
	clear(m.plugins)
}

func (m *Manager) LoadAll(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := m.open()
	if err != nil {
		return err
	}
	defer root.Close()
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	state := maps.Clone(m.state)
	owners := make(map[string]string)
	for id, record := range state {
		if _, err := root.Lstat(record.File); errors.Is(err, fs.ErrNotExist) {
			delete(state, id)
			continue
		}
		if _, exists := owners[record.File]; exists {
			owners[record.File] = "" // Ambiguous records cannot establish ownership.
		} else {
			owners[record.File] = id
		}
	}
	var pending []*entry
	type failure struct {
		path string
		err  error
	}
	var failures []failure
	counts := make(map[string]int)
	previous := make(map[string]*entry)
	for _, old := range m.plugins {
		previous[old.path] = old
	}
	for _, file := range files {
		path := file.Name()
		if file.IsDir() {
			path = filepath.Join(path, "index.js")
			if _, err := root.Lstat(path); errors.Is(err, fs.ErrNotExist) {
				continue
			}
		} else if !strings.HasSuffix(path, ".js") {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		e, err := m.load(ctx, root, path)
		if err == nil && owners[path] != "" && owners[path] != e.status.ID {
			err = errors.New("plugin id changed")
		}
		if err != nil {
			failures = append(failures, failure{path, err})
			continue
		}
		pending = append(pending, e)
		counts[e.status.ID]++
	}
	// Finish discovery first. Once publication starts, complete the batch even
	// if the caller goes away, keeping the registry and state file in sync.
	if err := ctx.Err(); err != nil {
		return err
	}
	m.broken = nil
	seen := make(map[string]bool)
	for _, failure := range failures {
		path := failure.path
		if old := previous[path]; old != nil {
			old.status.Error = failure.err.Error()
			seen[old.status.ID] = true
			continue
		}
		status := PluginStatus{Path: filepath.Join(m.opts.Dir, path), Error: failure.err.Error()}
		if id := owners[path]; id != "" && m.plugins[id] == nil {
			record := state[id]
			status.ID, status.SourceURL, status.InstalledAt = id, record.SourceURL, record.InstalledAt
			// Keep the requested enabled state on disk until explicitly disabled.
			m.plugins[id] = &entry{path: path, status: status}
			seen[id] = true
		} else {
			m.broken = append(m.broken, status)
		}
	}
	// Never hand a session to a duplicate just because it sorts first.
	for _, e := range pending {
		id := e.status.ID
		var loadErr error
		if seen[id] || counts[id] > 1 && state[id].File != e.path {
			loadErr = fmt.Errorf("duplicate plugin id %q", id)
		} else if old := previous[e.path]; old != nil && old.status.ID != id {
			loadErr = errors.New("plugin id changed")
		} else {
			loadErr = m.publish(e)
		}
		if loadErr != nil {
			if old := previous[e.path]; old != nil {
				old.status.Error = loadErr.Error()
				seen[old.status.ID] = true
			} else {
				e.status.Enabled = false
				e.status.Error = loadErr.Error()
				m.broken = append(m.broken, e.status)
			}
			continue
		}
		seen[id] = true
		state[id] = e.record()
	}
	for id, e := range m.plugins {
		if !seen[id] {
			m.deactivate(e)
			delete(m.plugins, id)
		}
	}
	if maps.Equal(state, m.state) {
		return nil
	}
	return m.save(root, state)
}

func (m *Manager) List() []PluginStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.broken)
	for _, e := range m.plugins {
		out = append(out, e.status)
	}
	slices.SortFunc(out, func(a, b PluginStatus) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// Save configuration before publishing. Roll it back if registration fails.
func (m *Manager) commit(root *os.Root, e *entry) (PluginStatus, error) {
	prev := m.state
	state := maps.Clone(prev)
	state[e.status.ID] = e.record()
	if err := m.save(root, state); err != nil {
		return PluginStatus{}, err
	}
	if err := m.publish(e); err != nil {
		return PluginStatus{}, errors.Join(err, m.save(root, prev))
	}
	return e.status, nil
}

func (m *Manager) InstallFromBytes(ctx context.Context, filename string, code []byte, sourceURL string) (PluginStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return PluginStatus{}, err
	}
	if filename != filepath.Base(filename) || !filepath.IsLocal(filename) || !strings.HasSuffix(filename, ".js") || strings.ContainsAny(filename, "\\\x00:") {
		return PluginStatus{}, fmt.Errorf("%w: invalid plugin filename %q", ErrInvalidParams, filename)
	}
	root, err := m.open()
	if err != nil {
		return PluginStatus{}, err
	}
	defer root.Close()
	e, err := m.prepare(ctx, filename, code)
	if err != nil {
		return PluginStatus{}, err
	}
	if old := m.plugins[e.status.ID]; old != nil && old.path != filename {
		return PluginStatus{}, fmt.Errorf("plugin %q already installed at %s", e.status.ID, old.path)
	}
	for id, old := range m.plugins {
		if old.path == filename && id != e.status.ID {
			return PluginStatus{}, fmt.Errorf("file %q belongs to plugin %q", filename, id)
		}
	}
	if sourceURL != "" {
		e.status.SourceURL = sourceURL
	}
	before, err := readFile(root, filename)
	exists := err == nil
	if exists {
		if old := m.plugins[e.status.ID]; old == nil || old.path != filename {
			return PluginStatus{}, fmt.Errorf("file %q already exists", filename)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return PluginStatus{}, err
	}
	if err := ctx.Err(); err != nil {
		return PluginStatus{}, err
	}
	if err = writeFile(root, filename, code); err != nil {
		return PluginStatus{}, err
	}
	status, err := m.commit(root, e)
	if err != nil {
		if exists {
			err = errors.Join(err, writeFile(root, filename, before))
		} else {
			err = errors.Join(err, root.Remove(filename))
		}
	}
	return status, err
}

func (m *Manager) InstallFromFile(ctx context.Context, path string) (PluginStatus, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return PluginStatus{}, err
	}
	defer root.Close()
	filename := filepath.Base(path)
	code, err := readFile(root, filename)
	if err != nil {
		return PluginStatus{}, err
	}
	return m.InstallFromBytes(ctx, filename, code, "")
}

func (m *Manager) SetEnabled(ctx context.Context, id string, enabled bool) (PluginStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return PluginStatus{}, err
	}
	old := m.plugins[id]
	if old == nil {
		return PluginStatus{}, fmt.Errorf("unknown plugin %q", id)
	}
	if old.status.Enabled == enabled && m.state[id].Enabled == enabled {
		return old.status, nil
	}
	root, err := m.open()
	if err != nil {
		return PluginStatus{}, err
	}
	defer root.Close()
	e := *old
	if enabled {
		fresh, err := m.load(ctx, root, e.path)
		if err != nil {
			return old.status, err
		}
		if fresh.status.ID != id {
			return old.status, errors.New("plugin id changed")
		}
		e = *fresh
	}
	e.status.Enabled = enabled
	if err := ctx.Err(); err != nil {
		return old.status, err
	}
	return m.commit(root, &e)
}

func (m *Manager) Reload(ctx context.Context, id string) (PluginStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return PluginStatus{}, err
	}
	old := m.plugins[id]
	if old == nil {
		return PluginStatus{}, fmt.Errorf("unknown plugin %q", id)
	}
	root, err := m.open()
	if err != nil {
		return old.status, err
	}
	defer root.Close()
	e, err := m.load(ctx, root, old.path)
	if ctx.Err() != nil {
		return old.status, ctx.Err()
	}
	if err == nil && e.status.ID != id {
		err = errors.New("plugin id changed")
	}
	if err == nil {
		err = m.publish(e)
	}
	if err != nil {
		old.status.Error = err.Error()
		return old.status, err
	}
	return e.status, nil
}

func (m *Manager) Remove(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	e := m.plugins[id]
	if e == nil {
		return fmt.Errorf("unknown plugin %q", id)
	}
	root, err := m.open()
	if err != nil {
		return err
	}
	defer root.Close()
	prev := m.state
	state := maps.Clone(prev)
	delete(state, id)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err = m.save(root, state); err != nil {
		return err
	}
	if err = root.Remove(e.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(err, m.save(root, prev))
	}
	m.deactivate(e)
	delete(m.plugins, id)
	if dir := filepath.Dir(e.path); dir != "." {
		// Leave any unrelated files in the bundle directory intact.
		if err = root.Remove(filepath.Join(dir, "icon.svg")); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("plugin %s: cleaning up icon: %v", id, err)
		}
		files, err := fs.ReadDir(root.FS(), dir)
		if err == nil && len(files) == 0 {
			err = root.Remove(dir)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("plugin %s: cleaning up bundle: %v", id, err)
		}
	}
	return nil
}
