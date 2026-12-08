#!/usr/bin/env python3
"""AI 反馈智能收集与聚类分析 CLI 工具. 用法：python3 scripts/ai_analyze_feedback.py [--json]"""
import json, os, sys

BASE_DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
if BASE_DIR not in sys.path: sys.path.insert(0, BASE_DIR)
try: from server.nodekit.ai_feedback import analyze_feedback_entries
except ModuleNotFoundError: from nodekit.ai_feedback import analyze_feedback_entries

DATA_DIR = os.environ.get("DATA_DIR") or ("/opt/web-data" if os.path.exists("/opt/web-data") else os.path.join(BASE_DIR, "tests", "data"))


def load_feedbacks():
    fb_file, items = os.path.join(DATA_DIR, "feedback.jsonl"), []
    if not os.path.exists(fb_file): return items
    with open(fb_file, encoding="utf-8") as f:
        for ln in f:
            if s := ln.strip():
                try: items.append(json.loads(s))
                except Exception: pass
    return items


def main():
    a = analyze_feedback_entries(load_feedbacks())
    if "--json" in sys.argv: print(json.dumps(a, ensure_ascii=False, indent=2)); return
    print(f"{'='*60}\n Evergreen OwnLine AI 反馈智能聚类分析简报\n{'='*60}\n数据源路径: {os.path.join(DATA_DIR, 'feedback.jsonl')}\n反馈总样本: {a['total_count']} 条 | 紧急度: {a['urgency'].upper()}\n整体概括  : {a['summary']}\n{'-'*60}")
    clusters = a.get("clusters") or []
    if not clusters: print("暂无异常聚类，系统各节点运行稳定。")
    for i, c in enumerate(clusters, 1):
        print(f"[{i}] {c['name']} (共 {c['count']} 次反馈)\n    受影响节点: {', '.join(c['affected_nodes']) or '全局/未绑定单一节点'}")
        if c.get("sample_quotes"): print(f"    用户原声  : \"{c['sample_quotes'][0]}\"")
        print(f"    AI排查建议: {c['proposed_fix']}\n")
    if items := (a.get("action_items") or []):
        print("=" * 60 + "\n AI 推荐修复动作待办:\n" + "\n".join(f"  {i}. {x}" for i, x in enumerate(items, 1)) + "\n" + "=" * 60)


if __name__ == "__main__":
    main()
