#!/usr/bin/env python3
"""Check upstream sing-box & Caddy releases, verify checksums, and prepare contracts/dependencies.json updates."""
from __future__ import annotations

import argparse
import datetime
import hashlib
import json
import os
import re
import sys
import tarfile
import urllib.parse
import urllib.request
from pathlib import Path, PurePosixPath

ROOT = Path(__file__).resolve().parent.parent
DEPS_PATH = ROOT / "contracts" / "dependencies.json"
OFFICIAL_HOSTS = {
    "api.github.com",
    "github.com",
    "codeload.github.com",
    "objects.githubusercontent.com",
    "release-assets.githubusercontent.com",
}


def parse_semver(version: str) -> tuple[int, int, int]:
    m = re.match(r"^v?(\d+)\.(\d+)(?:\.(\d+))?", str(version or "").strip())
    return (int(m.group(1)), int(m.group(2)), int(m.group(3) or 0)) if m else (0, 0, 0)


def _is_official_https(url: str) -> bool:
    p = urllib.parse.urlsplit(url)
    return p.scheme == "https" and p.hostname in OFFICIAL_HOSTS and p.port in (None, 443) and not p.username and not p.password


class _OfficialRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        if not _is_official_https(newurl):
            raise ValueError(f"redirected outside official hosts: {newurl}")
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def _default_fetch_bytes(url: str, *, accept: str = "*/*", timeout: int = 120) -> bytes:
    if not _is_official_https(url):
        raise ValueError(f"URL outside official hosts: {url}")
    opener = urllib.request.build_opener(_OfficialRedirectHandler())
    headers = {"User-Agent": "OwnLine-Upstream-Check", "Accept": accept}
    token = os.environ.get("GITHUB_TOKEN") or os.environ.get("GH_TOKEN")
    if token and urllib.parse.urlsplit(url).hostname == "api.github.com":
        headers["Authorization"] = f"Bearer {token}"
    req = urllib.request.Request(url, headers=headers)
    with opener.open(req, timeout=timeout) as resp:
        if not _is_official_https(resp.geturl()):
            raise ValueError(f"final URL outside official hosts: {resp.geturl()}")
        return resp.read()


def parse_checksum_manifest(text: str, *, alg: str) -> dict[str, str]:
    hex_len = 64 if alg == "sha256" else 128
    out: dict[str, str] = {}
    pat = re.compile(rf"^\s*([0-9a-fA-F]{{{hex_len}}})\s+\*?(\S+)\s*$")
    for line in str(text or "").splitlines():
        if m := pat.match(line):
            out[m.group(2).lstrip("./")] = m.group(1).lower()
    return out


def fetch_latest_release(repo: str, *, fetcher=None) -> dict:
    fetch = fetcher or _default_fetch_bytes
    raw = fetch(f"https://api.github.com/repos/{repo}/releases/latest", accept="application/vnd.github.v3+json", timeout=30)
    data = json.loads(raw.decode("utf-8"))
    if data.get("prerelease") or data.get("draft"):
        raise ValueError(f"latest release for {repo} is prerelease/draft")
    return data


def _resolve_component_checksums(name: str, version: str, spec: dict, release_payload: dict, *, fetcher=None, download_dir: Path | None = None) -> dict[str, str]:
    fetch = fetcher or _default_fetch_bytes
    alg = spec["hash_algorithm"]
    assets = {a.get("name", ""): a.get("browser_download_url", "") for a in (release_payload.get("assets") or []) if isinstance(a, dict)}
    manifest_map: dict[str, str] = {}
    for cand_name in (f"caddy_{version}_checksums.txt", "checksums.txt", "SHA256SUMS", "sha256sums.txt"):
        if cand_name in assets and assets[cand_name]:
            manifest_map.update(parse_checksum_manifest(fetch(assets[cand_name], timeout=60).decode("utf-8", errors="replace"), alg=alg))
    out: dict[str, str] = {}
    for arch in ("amd64", "arm64"):
        url = spec["url_template"].format(version=version, arch=arch)
        filename = PurePosixPath(urllib.parse.urlsplit(url).path).name
        digest = manifest_map.get(filename, "")
        need_bytes = (not digest) or (download_dir is not None and arch == "amd64")
        if need_bytes:
            raw = fetch(url, timeout=180)
            computed = hashlib.new(alg, raw).hexdigest().lower()
            if digest and computed != digest:
                raise ValueError(f"{name} {arch} {alg} mismatch against official checksums")
            digest = digest or computed
            if download_dir is not None and arch == "amd64":
                download_dir.mkdir(parents=True, exist_ok=True)
                tar_path = download_dir / filename
                tar_path.write_bytes(raw)
                member = spec["archive_member_template"].format(version=version, arch=arch)
                with tarfile.open(tar_path, "r:gz") as tf:
                    extracted = tf.extractfile(member)
                    if extracted is None:
                        raise ValueError(f"{filename} missing member {member}")
                    bin_path = download_dir / name
                    bin_path.write_bytes(extracted.read())
                    bin_path.chmod(0o755)
        if not digest:
            raise ValueError(f"could not determine {alg} checksum for {name} {version} ({arch})")
        out[arch] = digest
    return out


def check_latest_dependencies(deps_path: Path = DEPS_PATH, *, fetcher=None, download_dir: Path | None = None) -> dict:
    current = json.loads(deps_path.read_text(encoding="utf-8"))
    report = {
        "ok": True,
        "checked_at": datetime.date.today().isoformat(),
        "has_updates": False,
        "components": {},
    }
    for name, spec in current["components"].items():
        rel = fetch_latest_release(spec["repo"], fetcher=fetcher)
        latest = str(rel.get("tag_name") or "").strip().lstrip("vV")
        if not re.fullmatch(r"\d+\.\d+\.\d+", latest):
            raise ValueError(f"invalid semver tag for {name}: {rel.get('tag_name')!r}")
        cur_ver = spec["version"]
        is_newer = parse_semver(latest) > parse_semver(cur_ver)
        target_ver = latest if is_newer else cur_ver
        checksums = _resolve_component_checksums(name, target_ver, spec, rel, fetcher=fetcher, download_dir=download_dir) if (is_newer or download_dir is not None) else dict(spec["checksums"])
        if is_newer:
            report["has_updates"] = True
        report["components"][name] = {
            "repo": spec["repo"],
            "current_version": cur_ver,
            "latest_version": latest,
            "has_update": is_newer,
            "hash_algorithm": spec["hash_algorithm"],
            "checksums": checksums,
        }
    return report


def apply_report(report: dict, deps_path: Path = DEPS_PATH) -> bool:
    data = json.loads(deps_path.read_text(encoding="utf-8"))
    changed = False
    for name, info in (report.get("components") or {}).items():
        if name not in data["components"] or not info.get("has_update"):
            continue
        data["components"][name]["version"] = info["latest_version"]
        data["components"][name]["checksums"] = {
            "amd64": info["checksums"]["amd64"],
            "arm64": info["checksums"]["arm64"],
        }
        changed = True
    if changed:
        data["updated_at"] = report.get("checked_at") or datetime.date.today().isoformat()
        deps_path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    return changed


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Check or apply upstream sing-box & Caddy release updates.")
    parser.add_argument("--deps-file", type=Path, default=DEPS_PATH)
    parser.add_argument("--check-latest", action="store_true")
    parser.add_argument("--download-dir", type=Path, default=None)
    parser.add_argument("--output-json", type=Path, default=None)
    parser.add_argument("--apply-json", type=Path, default=None)
    args = parser.parse_args(argv)
    if args.apply_json:
        report = json.loads(args.apply_json.read_text(encoding="utf-8"))
        changed = apply_report(report, deps_path=args.deps_file)
        print(json.dumps({"ok": True, "changed": changed}))
        return 0
    if args.check_latest:
        report = check_latest_dependencies(deps_path=args.deps_file, download_dir=args.download_dir)
        text = json.dumps(report, indent=2, ensure_ascii=False)
        if args.output_json:
            args.output_json.parent.mkdir(parents=True, exist_ok=True)
            args.output_json.write_text(text + "\n", encoding="utf-8")
        print(text)
        return 0
    parser.error("specify --check-latest or --apply-json")
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
