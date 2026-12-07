#!/usr/bin/env python3
"""中转节点双落地高可用自愈守护进程（纯标准库，零外部依赖）。"""
import json
import os
import socket
import time

STATE_FILE = os.environ.get("RELAY_STATE_FILE", "/opt/web-data/relay_state.json")
DEFAULT_PROBE_TIMEOUT = 3.0
DEFAULT_FAIL_THRESHOLD = 2
DEFAULT_RECOVER_THRESHOLD = 3


def check_tcp_port(host, port, timeout=DEFAULT_PROBE_TIMEOUT):
    t0 = time.time()
    try:
        with socket.create_connection((host, int(port)), timeout=timeout):
            return True, int((time.time() - t0) * 1000)
    except Exception:
        return False, None


class RelayFailoverEngine:
    def __init__(self, primary_host, primary_port, fallback_host, fallback_port,
                 fail_threshold=DEFAULT_FAIL_THRESHOLD, recover_threshold=DEFAULT_RECOVER_THRESHOLD):
        self.primary_host, self.primary_port = primary_host, int(primary_port)
        self.fallback_host, self.fallback_port = fallback_host, int(fallback_port)
        self.fail_threshold, self.recover_threshold = fail_threshold, recover_threshold
        self.active_target = primary_host
        self.consecutive_primary_fails = 0
        self.consecutive_primary_successes = 0
        self.last_switch_time = None
        self.switch_history = []

    def evaluate_step(self, primary_ok, fallback_ok, now_ts=None):
        now_ts = now_ts or time.time()
        did_switch, reason = False, ""
        if primary_ok:
            self.consecutive_primary_successes += 1
            self.consecutive_primary_fails = 0
        else:
            self.consecutive_primary_fails += 1
            self.consecutive_primary_successes = 0

        if self.active_target == self.primary_host and self.consecutive_primary_fails >= self.fail_threshold:
            if fallback_ok:
                self.active_target, self.last_switch_time, did_switch = self.fallback_host, now_ts, True
                reason = f"主落地连续 {self.consecutive_primary_fails} 次探测失败，自动故障倒换至备用落地"
                self.switch_history.append({"time": now_ts, "to": self.fallback_host, "reason": reason})
            else:
                reason = "主落地与备用落地均不可达，保持当前路由不颠簸"
        elif self.active_target == self.fallback_host and self.consecutive_primary_successes >= self.recover_threshold:
            self.active_target, self.last_switch_time, did_switch = self.primary_host, now_ts, True
            reason = f"主落地已连续 {self.consecutive_primary_successes} 次探活正常，自动回切至主落地"
            self.switch_history.append({"time": now_ts, "to": self.primary_host, "reason": reason})
        return did_switch, self.active_target, reason

    def get_state(self):
        return {
            "active_target": self.active_target,
            "primary": {"host": self.primary_host, "port": self.primary_port},
            "fallback": {"host": self.fallback_host, "port": self.fallback_port},
            "consecutive_primary_fails": self.consecutive_primary_fails,
            "consecutive_primary_successes": self.consecutive_primary_successes,
            "last_switch_time": self.last_switch_time,
            "history": self.switch_history[-10:],
        }


def save_relay_state(state, path=STATE_FILE):
    try:
        os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
        tmp = path + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(state, f, ensure_ascii=False, indent=2)
        os.replace(tmp, path)
        return True
    except Exception:
        return False
