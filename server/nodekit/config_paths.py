"""系统配置路径与目录常量集中管理模块。"""
from __future__ import annotations

import os
from pathlib import Path

WEB_DIR = Path(os.environ.get("LADDER_WEB", "/opt/web"))
DATA_DIR = Path(os.environ.get("LADDER_DATA", "/opt/web-data"))
NODES_FILE, STATUS_FILE, SERVERS_FILE = DATA_DIR / "nodes.json", DATA_DIR / "status.json", DATA_DIR / "servers.json"
USAGE_FILE, SETTINGS_FILE, EVENTS_LOG_FILE = DATA_DIR / "usage.json", DATA_DIR / "settings.json", DATA_DIR / "events.log"
ALERT_FILE, ALERT_STATE_FILE = DATA_DIR / "alert.json", DATA_DIR / "alert_state.json"
IPHEALTH_FILE, FEEDBACK_FILE = DATA_DIR / "iphealth.json", DATA_DIR / "feedback.jsonl"
CADDYFILE = Path(os.environ.get("CADDYFILE_PATH", "/etc/caddy/Caddyfile"))
