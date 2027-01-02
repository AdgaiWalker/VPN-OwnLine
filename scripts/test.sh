#!/usr/bin/env bash
# Offline full test gate (parallel across CPU cores, zero production impact).
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
PYTHON_BIN="python3"; [ -x "$ROOT/.venv/bin/python" ] && PYTHON_BIN="$ROOT/.venv/bin/python"

exec "$PYTHON_BIN" - "$ROOT" "$PYTHON_BIN" <<'PYEOF'
import atexit, glob, os, re, shutil, subprocess, sys, tempfile, threading, time
from concurrent.futures import ThreadPoolExecutor

root, py = sys.argv[1], sys.argv[2]
os.chdir(root); t0 = time.perf_counter()

cpus = os.cpu_count() or 4
go_p = max(1, min(4, cpus // 2))
vitest_workers = max(1, min(4, cpus // 2))
skip_ui = os.environ.get("OWNLINE_SKIP_UI", "") == "1"
skip_go = os.environ.get("OWNLINE_SKIP_GO", "") == "1"

# Pre-build Go contract binaries once so Python contract suites reuse them
# instead of invoking separate `go build` subprocesses.
prebuilt_dir = os.environ.get("OWNLINE_TEST_BIN_DIR", "").strip()
created_bin_dir = None
if not prebuilt_dir and not skip_go and os.path.isfile("go/go.mod") and shutil.which("go"):
    created_bin_dir = tempfile.mkdtemp(prefix="ownline-test-bins-")
    atexit.register(lambda d=created_bin_dir: shutil.rmtree(d, ignore_errors=True))
    prebuilt_dir = created_bin_dir
    suffix = ".exe" if os.name == "nt" else ""
    mod_args = ["-mod=vendor"] if os.path.isdir("go/vendor") else []
    build_env = dict(os.environ, CGO_ENABLED="0", GOPROXY="off")

    def _prebuild(cmd_name: str):
        out = os.path.join(prebuilt_dir, f"{cmd_name}{suffix}")
        res = subprocess.run(
            ["go", "build", *mod_args, "-o", out, f"./cmd/{cmd_name}"],
            cwd=os.path.join(root, "go"),
            env=build_env,
            capture_output=True,
            text=True,
        )
        return cmd_name, res.returncode, res.stderr or res.stdout

    with ThreadPoolExecutor(max_workers=2) as bex:
        build_results = list(bex.map(_prebuild, ("ownline", "ownlined")))
    for name, rc, err in build_results:
        if rc != 0:
            print(f" [FAIL] pre-build ./cmd/{name} failed (rc={rc}):\n{err}", file=sys.stderr)
            sys.exit(1)

SLOW_FIRST = {
    "tests/test_delivery_check.py": 0,
    "tests/test_go_installer.py": 1,
    "tests/contract/test_http_contract.py": 2,
    "tests/contract/test_local_setup_contract.py": 3,
    "tests/test_onboarding_and_coldstart.py": 4,
}
PY_TESTS = sorted(glob.glob("tests/test_*.py") + glob.glob("tests/contract/test_*.py"), key=lambda p: (SLOW_FIRST.get(p, 99), p))
JS_TESTS = sorted(glob.glob("tests/*.test.js"))
SH_FILES = sorted(f for pat in ("deploy/*.sh", "scripts/*.sh", "scripts/ops/*.sh") for f in glob.glob(pat) if os.path.isfile(f))
FAST_UT = (
    "import socketserver, sys, unittest; _sf = socketserver.BaseServer.serve_forever; "
    "socketserver.BaseServer.serve_forever = lambda self, poll_interval=0.01: _sf(self, min(poll_interval, 0.01)); "
    "unittest.main(module=None, argv=['unittest', *sys.argv[1:]])"
)

jobs = [(1, f, [py, "-c", FAST_UT, f], "py") for f in PY_TESTS]
if not skip_ui and os.path.isdir("ui/node_modules") and shutil.which("node"):
    jobs.append((2, "ui/ -> web/ entries sync", ["node", "ui/scripts/build_entries.mjs", "--check"], "one"))
    if shutil.which("pnpm"):
        jobs.append((2, "pnpm --dir ui typecheck", ["pnpm", "--dir", "ui", "typecheck"], "one"))
        jobs.append((2, "pnpm --dir ui test (vitest)", ["pnpm", "--dir", "ui", "exec", "vitest", "run", f"--maxWorkers={vitest_workers}"], "one"))
if os.path.isfile("scripts/sync_contracts.py"): jobs.append((2, "contracts -> go/ui sync", [py, "scripts/sync_contracts.py", "--check"], "one"))
if os.path.isfile("scripts/sync_embed.py"): jobs.append((2, "web/deploy -> go embed sync", [py, "scripts/sync_embed.py", "--check"], "one"))
if os.path.isfile("scripts/zero_drift.py") and os.path.isfile("zero-drift.toml"): jobs.append((2, "zero-drift -> links/state/adr", [py, "scripts/zero_drift.py", "check"], "one"))
if os.path.isfile("scripts/lint_repo_invariants.py"): jobs.append((2, "lint-invariants -> code/security/seams", [py, "scripts/lint_repo_invariants.py"], "one"))
if os.path.isfile("scripts/lint_go_invariants.py"): jobs.append((2, "lint-go-invariants -> go/ui/contracts", [py, "scripts/lint_go_invariants.py"], "one"))
if not skip_go and os.path.isfile("go/go.mod") and shutil.which("go"):
    go_cmd = ["go", "test", "-mod=vendor", "-race", f"-p={go_p}", "./..."] if os.path.isdir("go/vendor") else ["go", "test", "-race", f"-p={go_p}", "./..."]
    jobs.append((2, "go test -mod=vendor -race ./...", go_cmd, "go"))
if JS_TESTS and shutil.which("node"): jobs.append((2, "tests/*.test.js", ["node", "--test", *JS_TESTS], "js"))
sh_cmd = "set -eu\n" + "\n".join(f'/bin/bash -n "{f}"' for f in SH_FILES) + '\nFORWARD_ARGS=(); /bin/bash -c \'set -eu; args=("${FORWARD_ARGS[@]+"${FORWARD_ARGS[@]}"}"); echo ${#args[@]}\' >/dev/null\n'
jobs.append((3, f"shell syntax ({len(SH_FILES)} scripts) + Bash 3.2", ["/bin/bash", "-c", sh_cmd], "zero"))

# The frontend check builds and removes ui/apps/web/.tmp-build-* directories.
# The repository linter walks the tree at the same time, so serialize only
# those two jobs while leaving the rest of the gate parallel.
BUILD_SCAN_LOCK = threading.Lock()

def _prio(j):
    st, lbl, _, mode = j
    if mode == "go": return 0
    if lbl in SLOW_FIRST: return 1 + SLOW_FIRST[lbl]
    return 15 if lbl == "tests/*.test.js" else (20 if st == 1 else 30)

def _run(j):
    st, lbl, cmd, mode = j
    if mode == "go":
        env = dict(os.environ, GOPROXY="off")
    elif mode == "js":
        env = dict(os.environ, NODE_NO_WARNINGS="1")
    elif mode == "py" and prebuilt_dir:
        env = dict(os.environ, OWNLINE_TEST_BIN_DIR=prebuilt_dir)
    else:
        env = None
    cwd = os.path.join(root, "go") if mode == "go" else None
    if lbl in {"ui/ -> web/ entries sync", "lint-invariants -> code/security/seams", "lint-go-invariants -> go/ui/contracts"}:
        with BUILD_SCAN_LOCK:
            p = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True)
    else:
        p = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True)
    out = (p.stdout or "") + ("\n" + p.stderr if p.stderr else "")
    n = 1 if (p.returncode == 0 and mode == "one") else 0
    if p.returncode == 0 and mode == "py" and (ms := re.findall(r"(?:^通过 (\d+) 项$|^Ran (\d+) test)", out, re.M)):
        n = int(ms[-1][0] or ms[-1][1])
    elif p.returncode == 0 and mode == "js" and (ms := re.findall(r"^(?:ℹ|#) pass (\d+)$", out, re.M)):
        n = int(ms[-1])
    elif p.returncode == 0 and mode == "go":
        n = len(re.findall(r"^ok\s+", out, re.M))
    return (st, lbl, p.returncode, n, out)

workers = min(len(jobs), max(2, cpus))
results = [None] * len(jobs)
with ThreadPoolExecutor(max_workers=workers) as ex:
    for fut, idx in {ex.submit(_run, jobs[i]): i for i in sorted(range(len(jobs)), key=lambda i: _prio(jobs[i]))}.items():
        results[idx] = fut.result()

print(f"=========================================\n Evergreen OwnLine Full Test Gate\n Python: {py} | Workers: {workers}\n=========================================")
titles = {
    1: "--- [1/3] tests/test_*.py & contract suites ---",
    2: "--- [2/3] static gates, Go -race & tests/*.test.js ---",
    3: "--- [3/3] shell syntax & Bash 3.2 compatibility ---",
}
total = failed = 0
for st in (1, 2, 3):
    print(f"\n{titles[st]}")
    for rst, lbl, rc, n, out in results:
        if rst != st: continue
        if rc == 0:
            total += n; print(f"  [PASS] {lbl:<42} {f'{n} passed' if n else 'OK'}")
        else:
            failed += 1; print(f"  [FAIL] {lbl:<42} rc={rc}")
            lines = out.strip().splitlines()
            fail_lines = [ln for ln in lines if re.search(r"(?:^--- FAIL:|^FAIL\b|WARNING: DATA RACE|panic:|^\s+.*_test\.go:\d+:)", ln)]
            snippet = fail_lines[:24] if fail_lines else lines[-12:]
            for line in snippet: print(f"         {line}")

dt = time.perf_counter() - t0
print("\n=========================================")
if failed:
    print(f" [FAIL] {failed} failed, {total} passed in {dt:.2f}s"); sys.exit(1)
print(f" [PASS] All gates green: {total} checks/tests passed in {dt:.2f}s\n=========================================")
PYEOF