#!/usr/bin/env bash
# Offline full test gate (parallel across CPU cores, zero production impact).
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
PYTHON_BIN="python3"; [ -x "$ROOT/.venv/bin/python" ] && PYTHON_BIN="$ROOT/.venv/bin/python"

exec "$PYTHON_BIN" - "$ROOT" "$PYTHON_BIN" <<'PYEOF'
import glob, os, re, shutil, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor

root, py = sys.argv[1], sys.argv[2]
os.chdir(root); t0 = time.perf_counter()

NODEKIT_TESTS = [
    f"server/nodekit/{m}.py" for m in (
        "remote_config_tests", "quota_guard_tests", "reconcile_tests", "quota_api_tests",
        "tests", "verify_tests", "advise_tests", "hints_tests", "templates_tests",
        "subscriptions_tests", "logger_tests", "repair_tests", "provenance_tests",
        "lifecycle_tests", "relay_guard_tests", "host_traffic_tests", "ports_tests",
        "http_utils_tests", "node_manager_tests", "system_updater_tests",
        "join_token_tests", "warp_client_tests", "ai_feedback_tests", "traffic_stats_tests",
    )
]
SLOW_FIRST = {
    "tests/test_delivery_check.py": 0, "tests/test_upgrade_script_safety.py": 1,
    "tests/test_onboarding_and_coldstart.py": 2, "tests/test_local_setup_http.py": 3,
    "tests/test_node_backup.py": 4, "tests/test_historical_bugs_properties.py": 5,
    "tests/test_formal_invariants.py": 6, "tests/test_service_ownership.py": 7,
    "tests/test_safe_uninstall.py": 8, "tests/test_join_script_safety.py": 9,
}
PY_TESTS = sorted(glob.glob("tests/test_*.py") + glob.glob("tests/contract/test_*.py"), key=lambda p: (SLOW_FIRST.get(p, 99), p))
JS_TESTS = sorted(glob.glob("tests/*.test.js"))
SH_FILES = sorted(f for pat in ("deploy/*.sh", "server/*.sh", "scripts/*.sh", "scripts/ops/*.sh") for f in glob.glob(pat) if os.path.isfile(f))
FAST_UT = (
    "import socketserver, sys, unittest; _sf = socketserver.BaseServer.serve_forever; "
    "socketserver.BaseServer.serve_forever = lambda self, poll_interval=0.01: _sf(self, min(poll_interval, 0.01)); "
    "unittest.main(module=None, argv=['unittest', *sys.argv[1:]])"
)

jobs = [(1, f, [py, f], "py") for f in NODEKIT_TESTS] + [(2, f, [py, "-c", FAST_UT, f], "py") for f in PY_TESTS]
if os.path.isfile("scripts/build_web.py"): jobs.append((3, "web/src -> web/index.html", [py, "scripts/build_web.py", "--check"], "one"))
if os.path.isfile("scripts/sync_contracts.py"): jobs.append((3, "contracts -> python/go/ui sync", [py, "scripts/sync_contracts.py", "--check"], "one"))
if os.path.isfile("scripts/sync_embed.py"): jobs.append((3, "web/deploy -> go embed sync", [py, "scripts/sync_embed.py", "--check"], "one"))
if os.path.isfile("scripts/zero_drift.py") and os.path.isfile("zero-drift.toml"): jobs.append((3, "zero-drift -> links/state/adr", [py, "scripts/zero_drift.py", "check"], "one"))
if os.path.isfile("scripts/lint_repo_invariants.py"): jobs.append((3, "lint-invariants -> code/security/seams", [py, "scripts/lint_repo_invariants.py"], "one"))
if os.path.isfile("scripts/lint_go_invariants.py"): jobs.append((3, "lint-go-invariants -> go/ui/contracts", [py, "scripts/lint_go_invariants.py"], "one"))
if os.path.isfile("go/go.mod") and shutil.which("go"):
    go_cmd = ["go", "test", "-mod=vendor", "-race", "./..."] if os.path.isdir("go/vendor") else ["go", "test", "-race", "./..."]
    jobs.append((3, "go test -mod=vendor -race ./...", go_cmd, "go"))
if JS_TESTS and shutil.which("node"): jobs.append((3, "tests/*.test.js", ["node", "--test", *JS_TESTS], "js"))
sh_cmd = "set -eu\n" + "\n".join(f'/bin/bash -n "{f}"' for f in SH_FILES) + '\nFORWARD_ARGS=(); /bin/bash -c \'set -eu; args=("${FORWARD_ARGS[@]+"${FORWARD_ARGS[@]}"}"); echo ${#args[@]}\' >/dev/null\n'
jobs.append((4, f"shell syntax ({len(SH_FILES)} scripts) + Bash 3.2", ["/bin/bash", "-c", sh_cmd], "zero"))

def _prio(j):
    st, lbl, _, _ = j
    if lbl == "server/nodekit/remote_config_tests.py": return 0
    if lbl in SLOW_FIRST: return 1 + SLOW_FIRST[lbl]
    return 15 if lbl == "tests/*.test.js" else (20 if st == 2 else 30)

def _run(j):
    st, lbl, cmd, mode = j
    env = dict(os.environ, GOPROXY="off") if mode == "go" else None
    p = subprocess.run(cmd, cwd=(os.path.join(root, "go") if mode == "go" else None), env=env, capture_output=True, text=True)
    out = (p.stdout or "") + ("\n" + p.stderr if p.stderr else "")
    n = 1 if (p.returncode == 0 and mode == "one") else 0
    if p.returncode == 0 and mode == "py" and (ms := re.findall(r"(?:^通过 (\d+) 项$|^Ran (\d+) test)", out, re.M)):
        n = int(ms[-1][0] or ms[-1][1])
    elif p.returncode == 0 and mode == "js" and (ms := re.findall(r"^(?:ℹ|#) pass (\d+)$", out, re.M)):
        n = int(ms[-1])
    elif p.returncode == 0 and mode == "go":
        n = len(re.findall(r"^ok\s+", out, re.M))
    return (st, lbl, p.returncode, n, out)

workers = min(len(jobs), max(4, os.cpu_count() or 4))
results = [None] * len(jobs)
with ThreadPoolExecutor(max_workers=workers) as ex:
    for fut, idx in {ex.submit(_run, jobs[i]): i for i in sorted(range(len(jobs)), key=lambda i: _prio(jobs[i]))}.items():
        results[idx] = fut.result()

print(f"=========================================\n Evergreen OwnLine Full Test Gate\n Python: {py} | Workers: {workers}\n=========================================")
titles = {1: "--- [1/4] server/nodekit unit suites ---", 2: "--- [2/4] tests/test_*.py regression suites ---", 3: "--- [3/4] static gates & tests/*.test.js ---", 4: "--- [4/4] shell syntax & Bash 3.2 compatibility ---"}
total = failed = 0
for st in (1, 2, 3, 4):
    print(f"\n{titles[st]}")
    for rst, lbl, rc, n, out in results:
        if rst != st: continue
        if rc == 0:
            total += n; print(f"  [PASS] {lbl:<42} {f'{n} passed' if n else 'OK'}")
        else:
            failed += 1; print(f"  [FAIL] {lbl:<42} rc={rc}")
            for line in out.strip().splitlines()[-8:]: print(f"         {line}")

dt = time.perf_counter() - t0
print("\n=========================================")
if failed:
    print(f" [FAIL] {failed} failed, {total} passed in {dt:.2f}s"); sys.exit(1)
print(f" [PASS] All gates green: {total} checks/tests passed in {dt:.2f}s\n=========================================")
PYEOF
