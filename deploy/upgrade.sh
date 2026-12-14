#!/usr/bin/env bash
set -euo pipefail
exec /opt/web/ownlined upgrade --prepare "${1:-latest}"
