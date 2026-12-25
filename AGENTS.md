# Domain Rules (Evergreen OwnLine)

- **Human Confirmation Redlines**: Never delete a node, reset a server password, or reinstall a cloud host OS without explicit user confirmation.
- **Git Discipline**: Stage explicit paths only (never `git add .`, `git add -A`, `git reset --hard`, `git clean -fd`, or `--no-verify`).
- **Verification**: Run `./scripts/test.sh` offline before handoff (after `ui/` edits, run `node ui/scripts/build_entries.mjs && python3 scripts/sync_embed.py --sync`).
