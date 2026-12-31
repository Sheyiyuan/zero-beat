//go:build linux && !android

package notify

import (
	"context"
	"errors"
	"testing"

	"github.com/godbus/dbus/v5"
)

type recordedCall struct {
	dest   string
	path   dbus.ObjectPath
	method string
	flags  dbus.Flags
	args   []any
}

type fakeBusCaller struct {
	calls     []recordedCall
	nextID    uint32
	returnErr error
	closed    bool
}

func (f *fakeBusCaller) CallWithContext(_ context.Context, dest string, path dbus.ObjectPath, method string, flags dbus.Flags, args ...any) (uint32, error) {
	f.calls = append(f.calls, recordedCall{
		dest:   dest,
		path:   path,
		method: method,
		flags:  flags,
		args:   append([]any(nil), args...),
	})
	if f.returnErr != nil {
		return 0, f.returnErr
	}
	if f.nextID == 0 {
		f.nextID = 1
	}
	id := f.nextID
	f.nextID++
	return id, nil
}

func (f *fakeBusCaller) Close() error {
	f.closed = true
	return nil
}

func TestLinuxNotifyDefaultsAndHints(t *testing.T) {
	caller := &fakeBusCaller{nextID: 42}
	svc := newWithCaller(caller)

	id, err := svc.Notify(context.Background(), Message{
		Summary:   "夜空中最亮的星",
		Body:      "逃跑计划 · 世界",
		ImagePath: "/tmp/cover.jpg",
		Category:  "x-gnome.music",
		ExpireMS:  4000,
		Transient: true,
		Urgency:   UrgencyLow,
	})
	if err != nil {
		t.Fatalf("Notify failed: %v", err)
	}
	if id != 42 {
		t.Fatalf("returned id = %d, want 42", id)
	}
	if len(caller.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(caller.calls))
	}
	call := caller.calls[0]
	if call.dest != notifyBusName {
		t.Fatalf("dest = %q, want %q", call.dest, notifyBusName)
	}
	if call.path != notifyObjectPath {
		t.Fatalf("path = %q, want %q", call.path, notifyObjectPath)
	}
	if call.method != notifyMethod {
		t.Fatalf("method = %q, want %q", call.method, notifyMethod)
	}
	if len(call.args) != 8 {
		t.Fatalf("arg count = %d, want 8", len(call.args))
	}

	if got := call.args[0].(string); got != defaultAppName {
		t.Fatalf("app_name = %q, want %q", got, defaultAppName)
	}
	if got := call.args[1].(uint32); got != 0 {
		t.Fatalf("replaces_id = %d, want 0", got)
	}
	if got := call.args[2].(string); got != defaultAppIcon {
		t.Fatalf("app_icon = %q, want %q", got, defaultAppIcon)
	}
	if got := call.args[3].(string); got != "夜空中最亮的星" {
		t.Fatalf("summary = %q", got)
	}
	if got := call.args[4].(string); got != "逃跑计划 · 世界" {
		t.Fatalf("body = %q", got)
	}
	if actions := call.args[5].([]string); len(actions) != 0 {
		t.Fatalf("actions = %v, want empty", actions)
	}
	hints := call.args[6].(map[string]dbus.Variant)
	if v, ok := hints["urgency"]; !ok || v.Value() != byte(UrgencyLow) {
		t.Fatalf("urgency hint = %#v, want byte(0)", v)
	}
	if v, ok := hints["image-path"]; !ok || v.Value() != "/tmp/cover.jpg" {
		t.Fatalf("image-path hint = %#v, want /tmp/cover.jpg", v)
	}
	if v, ok := hints["category"]; !ok || v.Value() != "x-gnome.music" {
		t.Fatalf("category hint = %#v, want x-gnome.music", v)
	}
	if v, ok := hints["transient"]; !ok || v.Value() != true {
		t.Fatalf("transient hint = %#v, want true", v)
	}
	if got := call.args[7].(int32); got != 4000 {
		t.Fatalf("expire_timeout = %d, want 4000", got)
	}
}

func TestLinuxNotifyReplacesIDAndOptionalHintsOmitted(t *testing.T) {
	caller := &fakeBusCaller{nextID: 7}
	svc := newWithCaller(caller)

	id, err := svc.Notify(context.Background(), Message{
		AppName:    "Custom App",
		AppIcon:    "custom-icon",
		Summary:    "播放失败",
		Body:       "网络超时",
		ReplacesID: 7,
		ExpireMS:   5000,
		Urgency:    UrgencyNormal,
	})
	if err != nil {
		t.Fatalf("Notify failed: %v", err)
	}
	if id != 7 {
		t.Fatalf("returned id = %d, want 7", id)
	}
	call := caller.calls[0]
	if got := call.args[0].(string); got != "Custom App" {
		t.Fatalf("app_name = %q, want Custom App", got)
	}
	if got := call.args[1].(uint32); got != 7 {
		t.Fatalf("replaces_id = %d, want 7", got)
	}
	if got := call.args[2].(string); got != "custom-icon" {
		t.Fatalf("app_icon = %q, want custom-icon", got)
	}
	hints := call.args[6].(map[string]dbus.Variant)
	if v, ok := hints["urgency"]; !ok || v.Value() != byte(UrgencyNormal) {
		t.Fatalf("urgency hint = %#v, want byte(1)", v)
	}
	for _, key := range []string{"image-path", "category", "transient", "suppress-sound"} {
		if _, exists := hints[key]; exists {
			t.Fatalf("hint %q should be omitted when unset, got %#v", key, hints[key])
		}
	}
}

func TestLinuxNotifySuppressSoundHint(t *testing.T) {
	caller := &fakeBusCaller{nextID: 1}
	svc := newWithCaller(caller)

	if _, err := svc.Notify(context.Background(), Message{
		Summary:       "静音切歌通知",
		SuppressSound: true,
	}); err != nil {
		t.Fatalf("Notify(SuppressSound=true) failed: %v", err)
	}
	hints := caller.calls[0].args[6].(map[string]dbus.Variant)
	if v, ok := hints["suppress-sound"]; !ok || v.Value() != true {
		t.Fatalf("suppress-sound hint = %#v (ok=%v), want true", v, ok)
	}

	if _, err := svc.Notify(context.Background(), Message{
		Summary:       "有声切歌通知",
		SuppressSound: false,
	}); err != nil {
		t.Fatalf("Notify(SuppressSound=false) failed: %v", err)
	}
	hints = caller.calls[1].args[6].(map[string]dbus.Variant)
	if v, exists := hints["suppress-sound"]; exists {
		t.Fatalf("suppress-sound hint should be omitted when SuppressSound=false, got %#v", v)
	}
}

func TestLinuxNotifyErrorsAndClose(t *testing.T) {
	wantErr := errors.New("org.freedesktop.DBus.Error.ServiceUnknown")
	caller := &fakeBusCaller{returnErr: wantErr}
	svc := newWithCaller(caller)

	if _, err := svc.Notify(context.Background(), Message{Summary: "test"}); !errors.Is(err, wantErr) {
		t.Fatalf("Notify err = %v, want wrapping %v", err, wantErr)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.Notify(canceled, Message{Summary: "test"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Notify err = %v, want context.Canceled", err)
	}

	if err := svc.Close(); err != nil {
		t.Fatalf("Close err = %v", err)
	}
	if !caller.closed {
		t.Fatalf("expected underlying bus caller to be closed")
	}
	if _, err := svc.Notify(context.Background(), Message{Summary: "after close"}); !errors.Is(err, errServiceClosed) {
		t.Fatalf("Notify after Close err = %v, want errServiceClosed", err)
	}
}
