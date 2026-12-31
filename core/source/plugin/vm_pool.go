package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
	"github.com/sheyiyuan/zero-beat/core/source"
)

var ErrPluginTimeout = errors.New("plugin execution timed out")

type vmPool struct {
	program  *goja.Program
	manifest PluginManifest
	exports  map[string]bool
	state    *hostState
	network  *network
	slots    chan struct{}
	idle     chan *machine
}

type machine struct {
	rt               *goja.Runtime
	module           *goja.Object
	parse, stringify goja.Callable
	ctx              context.Context // only set while this VM is checked out
	state            *hostState
	network          *network
}

// A disposable probe reads metadata without account data or network access.
// Production VMs are created only on demand. Disable filesystem source-map
// loading for the shared program and for eval/Function in every VM.
func compile(ctx context.Context, filename string, code []byte, opts ManagerOptions) (*vmPool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(code) > maxScriptSize {
		return nil, errors.New("plugin script exceeds 2 MiB")
	}
	script := "(function(module, exports, host) {\n" + string(code) + "\n})"
	ast, err := goja.Parse(filename, script, parser.WithDisableSourceMaps)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	prog, err := goja.CompileAST(ast, false)
	if err != nil {
		return nil, err
	}
	n := opts.MaxVMs
	if n <= 0 {
		n = 2
	}
	p := &vmPool{
		program: prog, exports: make(map[string]bool), state: newHostState(),
		slots: make(chan struct{}, n), idle: make(chan *machine, n),
	}
	probe := newMachine(newHostState())
	err = probe.run(ctx, 2*time.Second, func() error {
		if err := probe.init(prog); err != nil {
			return err
		}
		raw, err := probe.json(probe.module.Get("manifest"))
		if err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &p.manifest); err != nil {
			return fmt.Errorf("manifest: %w", err)
		}
		for _, name := range probe.module.GetOwnPropertyNames() {
			if _, ok := goja.AssertFunction(probe.module.Get(name)); ok {
				p.exports[name] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err = p.manifest.validate(); err != nil {
		return nil, err
	}
	if p.manifest.Kind == kindLyrics && (!p.exports["searchLyrics"] || !p.exports["fetchLyrics"]) {
		return nil, errors.New("lyrics plugin must export searchLyrics and fetchLyrics")
	}
	p.network = newNetwork(p.manifest, opts)
	return p, nil
}

func newMachine(state *hostState) *machine {
	rt := goja.New()
	rt.SetParserOptions(parser.WithDisableSourceMaps)
	rt.SetMaxCallStackSize(256)
	j := rt.Get("JSON").ToObject(rt)
	parse, _ := goja.AssertFunction(j.Get("parse"))
	stringify, _ := goja.AssertFunction(j.Get("stringify"))
	return &machine{rt: rt, state: state, parse: parse, stringify: stringify}
}

func (v *machine) init(prog *goja.Program) error {
	host := v.installHost()
	val, err := v.rt.RunProgram(prog)
	if err != nil {
		return err
	}
	wrapper, ok := goja.AssertFunction(val)
	if !ok {
		return errors.New("invalid module wrapper")
	}
	module, exports := v.rt.NewObject(), v.rt.NewObject()
	if err = module.Set("exports", exports); err != nil {
		return err
	}
	result, err := wrapper(exports, module, exports, host)
	if err != nil {
		return err
	}
	if goja.IsUndefined(result) {
		result = module.Get("exports")
	}
	v.module, ok = result.(*goja.Object)
	if !ok {
		return errors.New("module must export an object")
	}
	return nil
}

// Only JSON crosses the VM boundary. This keeps live Go maps, methods and
// goja.Values out of the shared cache, other VMs and returned Core objects.
func (v *machine) json(value goja.Value) ([]byte, error) {
	if value == nil || goja.IsUndefined(value) {
		return []byte("null"), nil
	}
	raw, err := v.stringify(goja.Undefined(), value)
	if err != nil {
		return nil, err
	}
	if goja.IsUndefined(raw) {
		return nil, errors.New("expected JSON value")
	}
	return []byte(raw.String()), nil
}

func (v *machine) value(x any) goja.Value {
	raw, err := json.Marshal(x)
	if err != nil {
		panic(v.rt.NewTypeError("%s", err))
	}
	val, err := v.parse(goja.Undefined(), v.rt.ToValue(string(raw)))
	if err != nil {
		panic(err)
	}
	return val
}

// Stop (or join) the watchdog before releasing a VM. A late interrupt must
// never land in a subsequent invocation. The same deadline cancels native I/O.
func (v *machine) run(parent context.Context, timeout time.Duration, fn func() error) (err error) {
	ctx, cancel := context.WithTimeoutCause(parent, timeout, ErrPluginTimeout)
	defer cancel()
	v.ctx = ctx
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { v.rt.Interrupt(context.Cause(ctx)); close(done) })
	defer func() {
		if rec := recover(); rec != nil {
			v.module = nil
			err = fmt.Errorf("plugin panic (%T)", rec)
		}
		if !stop() {
			<-done
		}
		v.ctx = nil
		if ctx.Err() != nil || parent.Err() != nil {
			v.module = nil
		}
		if parent.Err() != nil {
			err = parent.Err()
		} else if ctx.Err() != nil {
			err = ErrPluginTimeout
		}
	}()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	err = fn()
	// Inspect thrown values while the watchdog still covers getters/toString.
	if exc, ok := err.(*goja.Exception); ok {
		code, detail := "", ""
		if obj, ok := exc.Value().(*goja.Object); ok {
			if message := obj.Get("message"); message != nil && !goja.IsUndefined(message) && !goja.IsNull(message) {
				detail = message.String()
			}
			if c := obj.Get("code"); c != nil && !goja.IsUndefined(c) && !goja.IsNull(c) {
				code = c.String()
			}
		}
		message := exc.Error()
		if detail != "" && !strings.Contains(message, detail) {
			message = detail
		}
		if code == "session_expired" || code == "ERR_SESSION_EXPIRED" || strings.Contains(message, "ERR_SESSION_EXPIRED") {
			return fmt.Errorf("%w: %s", source.ErrSessionExpired, message)
		}
		return errors.New(message)
	}
	return err
}

// Metadata runs on synchronous UI and playback paths. Its budget includes
// time spent waiting for a slot as well as module initialization and JS.
const metadataTimeout = 50 * time.Millisecond

func (p *vmPool) metadata(name string, args ...any) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), metadataTimeout)
	defer cancel()
	return p.call(ctx, name, args...)
}

func (p *vmPool) retire() {
	if p != nil && p.network != nil && p.network.transport != nil {
		p.network.transport.CloseIdleConnections()
	}
}

func (p *vmPool) call(ctx context.Context, name string, args ...any) (raw []byte, err error) {
	if !p.exports[name] {
		return nil, fmt.Errorf("plugin %s does not export %s", p.manifest.ID, name)
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	var v *machine
	select {
	case v = <-p.idle:
	default:
		v = newMachine(p.state)
	}
	err = v.run(ctx, ms(p.manifest.TimeoutMS), func() error {
		if v.module == nil {
			if err := v.init(p.program); err != nil {
				return err
			}
			v.network = p.network
		}
		fn, ok := goja.AssertFunction(v.module.Get(name))
		if !ok {
			return fmt.Errorf("missing function %s", name)
		}
		values := make([]goja.Value, len(args))
		for i, arg := range args {
			values[i] = v.value(arg)
		}
		result, err := fn(v.module, values...)
		if err != nil {
			return err
		}
		raw, err = v.json(result)
		return err
	})
	// A normal JS exception unwinds to a reusable VM. Failed initialization,
	// cancellation and panics leave no reusable module.
	if v.module != nil {
		p.idle <- v
	}
	if err != nil {
		return nil, fmt.Errorf("%s.%s: %w", p.manifest.ID, name, err)
	}
	return raw, nil
}
