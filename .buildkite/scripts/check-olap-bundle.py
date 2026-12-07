#!/usr/bin/env python3
"""Check that iac/bundle's SQL files are the ones its manifest.json lists.

Every file in manifest.sources.templates must exist with its SHA-256, and no
.sql file may sit under sql/ without being listed. SOURCE must name the
manifest's contract version. The bundle is copied in from the Hermetiq
release, so a mismatch means a hand edit or a partial copy.
"""
import hashlib
import json
import pathlib
import sys


def check(bundle):
    manifest = json.loads((bundle / "manifest.json").read_text())
    problems = []
    listed = set()
    for template in manifest["sources"]["templates"]:
        path = template["path"]
        listed.add(path)
        file = bundle / path
        if not file.is_file():
            problems.append(f"{path}: listed in manifest.json but missing")
        elif hashlib.sha256(file.read_bytes()).hexdigest() != template["sha256"]:
            problems.append(f"{path}: SHA-256 doesn't match manifest.json")
    for file in sorted((bundle / "sql").rglob("*.sql")):
        path = file.relative_to(bundle).as_posix()
        if path not in listed:
            problems.append(f"{path}: not listed in manifest.json")
    version = manifest["contract_version"]
    if f"OLAP contract version: {version}" not in (bundle / "SOURCE").read_text():
        problems.append(f"SOURCE doesn't name contract {version}")
    return version, len(listed), problems


def main(argv):
    bundle = pathlib.Path(argv[1] if len(argv) > 1 else "iac/bundle")
    version, count, problems = check(bundle)
    if problems:
        print(f"{bundle} doesn't match its manifest:", file=sys.stderr)
        for problem in problems:
            print(f"  {problem}", file=sys.stderr)
        return 1
    print(f"bundle: contract {version}, all {count} file hashes match manifest.json")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
