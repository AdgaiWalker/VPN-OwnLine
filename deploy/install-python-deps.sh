#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PYTHON="${1:-$ROOT/.venv/bin/python}"; TARGET="${2:-}"; LOCKFILE="${3:-$ROOT/requirements.lock}"
PIP_ARGS=(--no-input --disable-pip-version-check --timeout 10 --retries 1 --require-hashes -r "$LOCKFILE")
[ -z "$TARGET" ] || PIP_ARGS+=(--target "$TARGET" --upgrade)
for index in 'https://mirrors.tuna.tsinghua.edu.cn/pypi/web/simple' 'https://pypi.org/simple'; do
  "$PYTHON" -m pip install "${PIP_ARGS[@]}" --index-url "$index" && exit 0
done
echo "无法安装经过校验的 Python 依赖，请检查网络后重试。" >&2; exit 1
