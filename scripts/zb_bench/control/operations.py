"""Shared, typed operations for HTTP and MCP clients."""
from __future__ import annotations

from pathlib import Path

from ..core.config import STATE_DIR
from ..emulator import flutter_shot, manager
from ..proxy.faults import BUILTIN_PRESETS, FaultRule, validate_response


def choice(*values):
    return {"type": "string", "enum": list(values)}


TEXT = {"type": "string", "minLength": 1}
FLAG = {"type": "boolean"}
OBJECT = {"type": "object"}
STRINGS = {"type": "array", "items": TEXT}
POSITIVE = {"type": "integer", "minimum": 1}
COUNT = {"type": "integer", "minimum": 0}
THEME = choice("light", "dark")
MODE = choice("passthrough", "dry-run")
PRESET = choice(*BUILTIN_PRESETS)
TIMES = {"type": ["integer", "null"], "minimum": 0}


def schema(required=(), **fields):
    return {"type": "object", "properties": fields, "required": list(required),
            "additionalProperties": False}


INPUTS = {
    "status": schema(),
    "emulator_status": schema(),
    "emulator_start": schema(avd=TEXT, gpu=choice("auto", "host", "guest", "swiftshader_indirect"),
                             headless=FLAG, port=POSITIVE, reverse=STRINGS, timeout=POSITIVE, fresh=FLAG),
    "emulator_stop": schema(serial=TEXT),
    "emulator_theme": schema(["theme"], serial=TEXT, theme=THEME),
    "emulator_shot": schema(serial=TEXT, out=TEXT),
    "flutter_shot": schema(["test_file"], test_file=TEXT, theme=choice("light", "dark", "both"),
                           serial=TEXT, avd=TEXT, headless=FLAG, keep_emulator=FLAG,
                           timeout=POSITIVE, dart_define=STRINGS),
    "fault_status": schema(),
    "fault_set": schema(mode=MODE, preset=PRESET, times=TIMES, clear=FLAG, remove_rule_id=TEXT,
                        dry_run_enqueue=OBJECT, dry_run_clear=FLAG),
    "timeline_list": schema(limit=POSITIVE, kind={"type": "string"}, since_seq=COUNT, clear=FLAG),
    "snapshot_manage": schema(["action"], action=choice("create", "list", "rollback"),
                              reason=TEXT, snapshot_id=TEXT, limit=POSITIVE),
    "daemon_rpc": schema(["method"], method=TEXT, params=OBJECT, isolated=FLAG),
}


def validate(args, spec):
    """Accept only the argument types declared by this operation."""
    if not isinstance(args, dict):
        raise ValueError("Expected an argument object")
    for key in spec["required"]:
        if key not in args:
            raise ValueError(f"Missing {key}")
    for key, value in args.items():
        field = spec["properties"].get(key)
        if field is None:
            raise ValueError(f"Unexpected argument {key}")
        kind = field["type"]
        if kind == "string":
            valid = (isinstance(value, str) and "\0" not in value
                     and len(value.strip()) >= field.get("minLength", 0)
                     and ("enum" not in field or value in field["enum"]))
        elif kind == "boolean":
            valid = type(value) is bool
        elif kind == "array":
            valid = isinstance(value, list) and all(isinstance(s, str) and s and "\0" not in s for s in value)
        elif kind == "object":
            valid = isinstance(value, dict)
        elif kind == ["integer", "null"] and value is None:
            valid = True
        else:
            valid = type(value) is int and value >= field["minimum"]
        if not valid:
            raise ValueError(f"Invalid {key}")


def add_rule(engine, args):
    optional = dict(id=TEXT, name=TEXT, description=TEXT, enabled=FLAG, match_host=TEXT,
                    match_path=TEXT, match_method=TEXT, host_or_path=FLAG, action=TEXT, status=POSITIVE,
                    headers=OBJECT, delay_ms=COUNT, chunk_bytes=COUNT, chunk_delay_ms=COUNT,
                    abort_after_bytes=COUNT, times=TIMES, hits=COUNT)
    validate({k: v for k, v in args.items() if k != "body"}, schema(**optional))
    return engine.add_rule(FaultRule(**args)).describe()


def _emulator_serial(tc, serial):
    serial = serial or manager.find_emulator(tc)
    if not serial:
        raise RuntimeError("No online emulator. Run ./zb emulator start.")
    return serial


class Operations:
    def __init__(self, runtime):
        self.runtime = runtime
        self.tc = runtime.tc

    def call(self, name, args):
        if name not in INPUTS:
            raise ValueError("Unknown operation")
        validate(args, INPUTS[name])
        serial = args.get("serial")
        if serial and not serial.startswith("emulator-"):
            raise ValueError("Refusing to control a physical device")
        return getattr(self, name)(**args)

    def status(self):
        return self.runtime.combined_status()

    def emulator_status(self):
        return manager.status(self.tc)

    def emulator_start(self, **options):
        return manager.start(self.tc, **options)

    def emulator_stop(self, serial=None):
        return {"stopped": manager.stop(self.tc, serial=serial)}

    def emulator_theme(self, theme, serial=None):
        serial = _emulator_serial(self.tc, serial)
        manager.set_theme(self.tc, serial, theme)
        return dict(serial=serial, theme=theme)

    def emulator_shot(self, serial=None, out=None):
        serial = _emulator_serial(self.tc, serial)
        path = Path(out) if out else STATE_DIR / "shots" / f"shot-{manager.timestamp()}.png"
        if path.suffix != ".png":
            raise ValueError("Expected a .png output path")
        return dict(serial=serial, **manager.capture_screenshot(self.tc, serial, path))

    def flutter_shot(self, test_file, **options):
        if test_file.startswith("-") or not test_file.endswith(".dart"):
            raise ValueError("Expected a Dart test file")
        if any("=" not in value or value.startswith("=") for value in options.get("dart_define", [])):
            raise ValueError("Expected KEY=VALUE in dart_define")
        out_dir = self.runtime.shots_dir / manager.timestamp()
        manifest = flutter_shot.run_flutter_shot(self.tc, test_file=test_file, out_dir=out_dir, **options)
        self.runtime.event_bus.emit("flutter.shot", test_file, dict(run_id=out_dir.name, ok=manifest["ok"]))
        return manifest

    def fault_status(self):
        return dict(**self.runtime.fault_engine.snapshot_state(), presets=list(BUILTIN_PRESETS))

    def fault_set(self, *, mode=None, preset=None, times=None, clear=False, remove_rule_id=None,
                  dry_run_enqueue=None, dry_run_clear=False):
        engine = self.runtime.fault_engine
        if times is not None and not preset:
            raise ValueError("times requires a preset")
        if dry_run_enqueue is not None:
            validate_response(dry_run_enqueue.get("status", 200), dry_run_enqueue.get("headers", {}))
        if clear:
            engine.clear_rules()
        if dry_run_clear:
            engine.clear_dry_run()
        if remove_rule_id:
            engine.remove_rule(remove_rule_id)
        if mode:
            engine.set_mode(mode)
        if preset:
            engine.enable_preset(preset, times)
        if dry_run_enqueue is not None:
            engine.enqueue_dry_run(dry_run_enqueue)
        state = self.fault_status()
        self.runtime.event_bus.emit("fault.changed", f"{state['mode']} · {len(state['rules'])} rules", state)
        return state

    def timeline_list(self, limit=50, kind=None, since_seq=0, clear=False):
        bus = self.runtime.event_bus
        if clear:
            bus.clear()
            return {"ok": True}
        return {"events": bus.list_events(min(limit, 2000), kind, since_seq)}

    def snapshot_manage(self, action, reason="manual", snapshot_id=None, limit=30):
        snapshots = self.runtime.snapshots
        if action == "create":
            return snapshots.create(reason)
        if action == "list":
            return {"snapshots": snapshots.list(limit)}
        if not snapshot_id:
            raise ValueError("Missing snapshot_id")
        return snapshots.rollback(snapshot_id)

    def daemon_rpc(self, **args):
        return self.runtime.daemon_rpc(**args)
