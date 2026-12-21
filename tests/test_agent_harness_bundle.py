"""Offline packaging contracts. No host, provider, or production configuration is loaded."""
from __future__ import annotations

import json
import os
import stat
import tempfile
import unittest
from pathlib import Path

from scripts.prepare_ownline_harness import ROOT, SKILL, prepare


class HarnessBundleTests(unittest.TestCase):
    def test_one_binary_one_skill_local_only(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            binary = root / "fixture"
            binary.write_bytes(b"packaging fixture; do not execute")
            binary.chmod(0o755)
            target = prepare(binary, root / 'OwnLine 中文 "agent"')
            tool = target / "bin/ownline"
            self.assertEqual(tool.read_bytes(), binary.read_bytes())
            self.assertTrue(tool.stat().st_mode & stat.S_IXUSR)
            if os.name != "nt":
                self.assertEqual(stat.S_IMODE(target.stat().st_mode), 0o700)
            for host in (target, target / "claude", target / "workbuddy"):
                self.assertEqual((host / SKILL).read_bytes(), (ROOT / SKILL).read_bytes())
            for name in ("claude/.mcp.json", "workbuddy/mcp.json"):
                config = json.loads((target / name).read_text(encoding="utf-8"))
                self.assertEqual(config, {"mcpServers": {"ownline": {
                    "command": str(tool), "args": ["mcp"], "type": "stdio",
                }}})
            metadata = json.loads((target / "workbuddy/connector-meta.json").read_text(encoding="utf-8"))
            self.assertEqual(metadata["type"], "mcp")
            self.assertNotIn("auth_mode", metadata)
            self.assertTrue((target / "workbuddy/icon.png").is_file())
            self.assertEqual(json.loads((target / "claude/.claude-plugin/plugin.json").read_text())["name"], "ownline")
            quoted = json.dumps(str(tool), ensure_ascii=False)
            codex = (target / "codex.toml").read_text(encoding="utf-8")
            self.assertIn('command = ' + quoted, codex)
            self.assertIn('args = ["mcp"]', codex)
            try:
                import tomllib
            except ImportError:
                pass  # Python <3.11 still checks the rendered text above.
            else:
                server = tomllib.loads(codex)["mcp_servers"]["ownline"]
                self.assertEqual(server["command"], str(tool))
                self.assertEqual(server["args"], ["mcp"])
            dsh = (target / "deepseek.patch.yml").read_text(encoding="utf-8")
            self.assertIn("command: " + quoted, dsh)
            self.assertIn("customSkillDirs: [" + json.dumps(str(target / "skills"), ensure_ascii=False) + "]", dsh)
            self.assertIn("transport: stdio", dsh)
            self.assertIn("failOnStartupError: true", dsh)
            self.assertNotIn('!!js', dsh)
            with self.assertRaises(FileExistsError):
                prepare(binary, target)
            self.assertEqual(tool.read_bytes(), binary.read_bytes())

    def test_missing_or_interpolated_paths_leave_no_files(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / 'agent'
            with self.assertRaises(FileNotFoundError):
                prepare(Path(tmp) / 'missing', output)
            self.assertFalse(output.exists())
            binary = Path(tmp) / 'fixture'
            binary.touch(mode=0o700)
            with self.assertRaises(ValueError):
                prepare(binary, Path(tmp) / '${HOME}')
            self.assertFalse((Path(tmp) / '${HOME}').exists())

    def test_read_only_deepseek_overlay_is_server_side_bounded(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            binary = root / "fixture"
            binary.write_bytes(b"packaging fixture; do not execute")
            binary.chmod(0o755)
            target = prepare(binary, root / "readonly", read_only=True)
            patch = (target / "deepseek.patch.yml").read_text(encoding="utf-8")
            self.assertIn('args: ["mcp", "--read-only"]', patch)
            self.assertNotIn('args: ["mcp"]', patch)
