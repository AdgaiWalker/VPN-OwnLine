#!/usr/bin/env python3
"""状态变化告警与死人开关（纯标准库，零额外依赖）。"""
import json, os, time, urllib.parse, urllib.request
from nodekit.store import AtomicJsonStore

DATA = os.environ.get("LADDER_DATA", "/opt/web-data")
CFG_PATH = os.path.join(DATA, "alert.json")
STATE_PATH = os.path.join(DATA, "alert_state.json")
STATUS_PATH = os.path.join(DATA, "status.json")
FAIL_THRESHOLD = 2


def _load_json(path, default):
    return AtomicJsonStore.load(path, default=default)


def _save_json(path, obj):
    AtomicJsonStore.dump(path, obj)


def evaluate(status, prev_state, fail_threshold=FAIL_THRESHOLD):
    nodes_prev = (prev_state or {}).get("nodes") or {}
    nodes_next, msgs = {}, []
    for name, st in (status or {}).items():
        if name.startswith("_") or not isinstance(st, dict):
            continue
        p = dict(nodes_prev.get(name) or {"streak": 0, "alerted": False, "reason": ""})
        bad = ("海外探活失败(%s)" % (st.get("reason") or "port")) if st.get("ok") is False else (
            ("国内连不上/疑似被墙(%s)" % (st.get("cn_reason") or "port")) if st.get("cn_ok") is False else "")
        if bad:
            p["streak"], p["reason"] = int(p.get("streak") or 0) + 1, bad
            if p["streak"] >= fail_threshold and not p.get("alerted"):
                p["alerted"] = True
                msgs.append("🔴 节点异常：%s — %s（连续 %d 次）" % (name, bad, p["streak"]))
        else:
            if p.get("alerted"):
                ms_txt = ("%dms" % st["ms"] if st.get("ms") is not None else "ok") + (" / 国内 %dms" % st["cn_ms"] if st.get("cn_ms") is not None else "")
                msgs.append("🟢 节点恢复：%s（%s）" % (name, ms_txt))
            p.update(streak=0, alerted=False, reason="")
        nodes_next[name] = p
    return {"nodes": nodes_next, "updated_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}, msgs


def send_message(cfg, text):
    if not cfg or not text:
        return False
    sent = False
    tg_tok, tg_chat = (cfg.get("telegram_bot_token") or "").strip(), (cfg.get("telegram_chat_id") or "").strip()
    if tg_tok and tg_chat:
        try:
            req = urllib.request.Request("https://api.telegram.org/bot%s/sendMessage" % tg_tok,
                                         data=urllib.parse.urlencode({"chat_id": tg_chat, "text": text}).encode(), method="POST")
            with urllib.request.urlopen(req, timeout=8) as r:
                sent = (r.status == 200) or sent
        except Exception:
            pass
    wh = (cfg.get("webhook_url") or "").strip()
    if wh:
        try:
            req = urllib.request.Request(wh, data=json.dumps({"text": text, "content": text}, ensure_ascii=False).encode(),
                                         headers={"Content-Type": "application/json; charset=utf-8"}, method="POST")
            with urllib.request.urlopen(req, timeout=8) as r:
                sent = (200 <= r.status < 300) or sent
        except Exception:
            pass
    return sent


def ping_heartbeat(cfg):
    hb = ((cfg or {}).get("heartbeat_url") or "").strip()
    if not hb:
        return False
    try:
        with urllib.request.urlopen(hb, timeout=6) as r:
            return 200 <= r.status < 300
    except Exception:
        return False


def check_and_notify(status=None):
    status = _load_json(STATUS_PATH, {}) if status is None else status
    new_state, msgs = evaluate(status, _load_json(STATE_PATH, {}))
    _save_json(STATE_PATH, new_state)
    cfg = _load_json(CFG_PATH, {})
    for m in msgs:
        try:
            from nodekit import logger
            logger.log("ERROR" if "异常" in str(m) else "SUCCESS", "ALERT", str(m))
        except Exception:
            pass
        send_message(cfg, m)
    ping_heartbeat(cfg)
    return msgs


if __name__ == "__main__":
    for m in check_and_notify():
        print(m)
