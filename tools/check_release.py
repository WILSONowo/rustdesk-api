"""Verify Rev release inputs locally. Run python3 tools/check_release.py ../web ../server."""
from pathlib import Path
import hashlib
import json
import subprocess
import sys

root = Path(__file__).resolve().parents[1]
for subdir in ("web", "web2"):
    legacy = root / "resources" / subdir
    if legacy.exists() or legacy.is_symlink():
        sys.exit("Remove unverified legacy Web client before packaging")
pins = json.loads((root / ".github/release-sources.json").read_text(encoding="utf8"))
if len(sys.argv) != 3:
    sys.exit("Usage: python3 tools/check_release.py WEB SERVER")


def git(path, *args):
    return subprocess.check_output(["git", "-C", str(path), *args], text=True).strip()


for name, directory in zip(("web", "server"), sys.argv[1:]):
    p = Path(directory).resolve()
    if git(p, "rev-parse", "HEAD") != pins[name]["commit"]:
        sys.exit(f"Wrong {name} revision")
    if git(p, "status", "--porcelain", "--ignore-submodules=none"):
        sys.exit(f"Dirty {name} checkout")
    if name == "server":
        common = p / "libs/hbb_common"
        if git(common, "rev-parse", "HEAD") != git(p, "rev-parse", "HEAD:libs/hbb_common"):
            sys.exit("Wrong hbb_common revision")
    else:
        out = p / "dist"
        if not (out / "index.html").is_file() or any(f.is_symlink() for f in out.rglob("*")):
            sys.exit("Missing or unsafe Web output")
        actual = {f.relative_to(out).as_posix(): hashlib.sha256(f.read_bytes()).hexdigest()
                  for f in out.rglob("*") if f.is_file()}
        expected = {s[66:]: s[:64] for s in (root / ".github/rev-web.sha256").read_text().splitlines()}
        if actual != expected:
            sys.exit("Web output does not match the pinned distribution")
    print(f"Verified {name} at {pins[name]['commit']}")
