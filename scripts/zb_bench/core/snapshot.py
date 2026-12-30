"""Per-workspace snapshots with an independent index, object store and history."""
from __future__ import annotations

from contextlib import contextmanager
from hashlib import sha256
import os
from pathlib import Path
import re
import subprocess
from threading import Lock

from .config import ISOLATED_ROOT, STATE_DIR
from .redact import redact_text


class SnapshotManager:
    def __init__(self, target=ISOLATED_ROOT, *, shadow_root=STATE_DIR / "shadow-git",
                 allow_repo_root=False, event_bus=None):
        self.target = Path(target).resolve()
        self.allow_repo_root = allow_repo_root
        self.event_bus = event_bus
        digest = sha256(str(self.target).encode()).hexdigest()[:12]
        self.git_dir = Path(shadow_root).resolve() / f"ws-{digest}.git"
        self._lock = Lock()
        self._guard()

    def _guard(self):
        if not self.allow_repo_root and os.path.lexists(self.target / ".git"):
            raise ValueError("Refusing a Git repository root without --allow-repo-root")
        if (".git" in self.target.parts or ".git" in self.git_dir.parts
                or self.git_dir.is_symlink() or self.target.resolve() != self.target
                or self.git_dir.resolve() != self.git_dir
                or self.target == self.git_dir or self.target in self.git_dir.parents
                or self.git_dir in self.target.parents):
            raise ValueError("Target and shadow repository must be separate and outside .git")

    @contextmanager
    def _exclusive(self):
        with self._lock:
            self._guard()
            self.git_dir.parent.mkdir(parents=True, exist_ok=True)
            with self.git_dir.with_suffix(".lock").open("a") as lock:
                if os.name == "posix":
                    import fcntl
                    fcntl.flock(lock, fcntl.LOCK_EX)
                yield

    def _git(self, *args, initializing=False) -> str:
        # A launcher invoked by Git may inherit a different index or object directory.
        env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)
        cmd = ["git"]
        if not initializing:
            cmd.extend([f"--git-dir={self.git_dir}", f"--work-tree={self.target}"])
        cwd = self.git_dir.parent if initializing or not self.target.exists() else self.target
        proc = subprocess.run([*cmd, *args], cwd=cwd, capture_output=True, env=env)
        if proc.returncode:
            raise RuntimeError(redact_text(proc.stderr.decode(errors="replace").strip())
                               or f"Shadow Git {args[0]} failed")
        return proc.stdout.decode("utf-8", errors="surrogateescape").rstrip("\n")

    def _init(self):
        self.target.mkdir(parents=True, exist_ok=True)
        if not (self.git_dir / "HEAD").exists():
            self._git("init", "--bare", "--template=", str(self.git_dir), initializing=True)
            self._git("config", "--local", "user.name", "Zero Beat DevBench")
            self._git("config", "--local", "user.email", "devbench@local")
            excludes = self.git_dir / "info/exclude"
            excludes.parent.mkdir(exist_ok=True)
            excludes.write_text(".git/\n__pycache__/\n*.pyc\n.DS_Store\n", encoding="utf-8")

    def _log(self, limit):
        if limit <= 0 or not (self.git_dir / "HEAD").exists():
            return []
        raw = self._git("log", "--all", "-z", "--format=%H%x00%h%x00%cI%x00%B", f"-{limit}")
        fields = iter(raw.split("\0"))
        return [dict(id=sha, short_id=short, created_at=date, reason=message.rstrip("\n"))
                for sha, short, date, message in zip(fields, fields, fields, fields)]

    def list(self, limit=30):
        return self._log(limit)

    def _nested(self):
        """Git clean may remove an otherwise empty parent of an excluded .git."""
        def fail(error):
            raise error

        for directory, dirs, files in os.walk(self.target, onerror=fail):
            if ".git" in dirs:
                dirs.remove(".git")
            elif ".git" not in files:
                continue
            path = Path(directory)
            if path != self.target:
                yield path.relative_to(self.target).as_posix()

    def _embedded(self, path):
        git = self.target / path / ".git"
        return (git / "HEAD").exists() or git.is_file()

    def _create(self, reason, allow_empty):
        self._init()
        # Embedded repositories are independent workspaces, not gitlinks.
        excluded = [f":(exclude,literal){path}" for path in self._nested() if self._embedded(path)]
        self._git("add", "-A", "--", ".", *excluded)
        changed = self._git("diff", "--cached", "--no-renames", "--name-only", "-z").count("\0")
        previous = self._log(1)
        if not changed and not allow_empty:
            raise ValueError("No changes to snapshot")
        tree = self._git("write-tree")
        parent = ["-p", previous[0]["id"]] if previous else []
        sha = self._git("commit-tree", tree, *parent, "-m", redact_text(reason))
        self._git("update-ref", "HEAD", sha, previous[0]["id"] if previous else "")
        return dict(**self._log(1)[0], target=str(self.target), changed_files=changed)

    def _created(self, result):
        if self.event_bus is not None:
            self.event_bus.emit("snapshot.created", result["reason"], result)

    def create(self, reason="manual", allow_empty=True):
        with self._exclusive():
            result = self._create(reason, allow_empty)
        self._created(result)
        return result

    def _resolve(self, snapshot_id):
        if re.fullmatch(r"[0-9a-fA-F]{4,64}", snapshot_id) and (self.git_dir / "HEAD").is_file():
            try:
                return self._git("rev-parse", "--verify", f"{snapshot_id}^{{commit}}")
            except RuntimeError:
                pass
        raise ValueError("Unknown snapshot ID")

    def _clean_command(self, restored):
        # Paths omitted from the backup must survive even if .gitignore changes.
        nested = set(self._nested())
        ignored = self._git("ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
        protected = {path.rstrip("/") for path in ignored.split("\0") if path}
        protected.update(path for path in nested if self._embedded(path))
        clean = ["clean", "-fd"]
        if nested or protected:
            blocked = nested | protected
            ancestors = {p.as_posix() for path in blocked for p in Path(path).parents}
            for revision in ("HEAD", restored):
                files = self._git("ls-tree", "-rz", "--name-only", revision).split("\0")
                for path in filter(None, files):
                    if (path in blocked or path in ancestors
                            or any(p.as_posix() in protected for p in Path(path).parents)):
                        raise ValueError("Restore conflicts with ignored files or a nested repository")
            for path in blocked:
                escaped = re.sub(r"([\\*?\[\]])", r"\\\1", path)
                clean.extend(["-e", f"/{escaped}"])
        return clean

    def rollback(self, snapshot_id):
        self._guard()
        restored = self._resolve(snapshot_id)
        short = self._git("rev-parse", "--short", restored)
        backup = None
        try:
            with self._exclusive():
                backup = self._create(f"pre-rollback (before {short})", True)
                clean = self._clean_command(restored)
                self._git("read-tree", "--reset", "-u", restored)
                self._git(*clean)
        finally:
            if backup:
                self._created(backup)
        result = dict(ok=True, restored_id=restored, pre_rollback_id=backup["id"], target=str(self.target))
        if self.event_bus is not None:
            self.event_bus.emit("snapshot.rollback", f"Restored {short}", result)
        return result
