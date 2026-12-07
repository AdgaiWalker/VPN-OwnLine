#!/usr/bin/env python3
"""预检 CLI：读 PROBE 输出文件，打印 ARCH=xxx 或失败原因（退出码 1）。"""
import sys

sys.path.insert(0, "/opt/web")
from nodekit import preflight


def main():
    if len(sys.argv) < 2:
        print("缺少探测结果文件")
        return 2
    info = preflight.parse_probe_output(open(sys.argv[1], encoding="utf-8", errors="ignore").read())
    ok, reason, hints = preflight.decide(info)
    if not ok:
        print(f"预检未通过：{hints[0] if hints else reason}\nREASON={reason}")
        return 1
    print(f"ARCH={preflight.map_arch(info['arch'])}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
