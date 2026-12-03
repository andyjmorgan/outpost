#!/usr/bin/env python3
"""Copies the wire fixtures into OutpostWireTests/Fixtures.

- internal/e2e/testdata/*.golden, byte for byte.
- The spec's capture files, extracted from their .json.md wrappers (one fenced json block each).
  The vault syncs only markdown, so the JSON travels inside it.

Usage: sync-fixtures.py [path to the "iOS App Spec" folder]
"""
import pathlib
import re
import shutil
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
SPEC = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else \
    pathlib.Path.home() / "Documents/Obsidian Vault/Projects/Outpost/iOS App Spec"
OUT = ROOT / "ios/OutpostKit/Tests/OutpostWireTests/Fixtures"
BLOCK = re.compile(r"^```json\n(.*?)\n```\s*$", re.S | re.M)


def main():
    OUT.mkdir(parents=True, exist_ok=True)
    for golden in sorted((ROOT / "internal/e2e/testdata").glob("*.golden")):
        shutil.copyfile(golden, OUT / golden.name)
        print(f"copied {golden.name}")
    for wrapper in sorted(list((SPEC / "assets/contract").glob("*.json.md")) +
                          list((SPEC / "assets/hostapi/captures").glob("*.json.md"))):
        blocks = BLOCK.findall(wrapper.read_text())
        if len(blocks) != 1:
            sys.exit(f"{wrapper}: expected one json block, found {len(blocks)}")
        target = OUT / wrapper.name.removesuffix(".md")
        target.write_text(blocks[0])
        print(f"extracted {target.name}")


if __name__ == "__main__":
    main()
