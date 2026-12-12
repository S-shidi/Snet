#!/usr/bin/env python3
"""Generate stable download metadata for the OSS mirror.

Usage: gen-version.py <dir> <tag>

Expects the release binaries already renamed to stable names inside <dir>:
  Snet-latest-mac.dmg, Snet-latest-win.exe, Snet-latest-android.apk
Writes <dir>/SHA256SUMS and <dir>/version.json.
"""
import sys, os, json, hashlib

if len(sys.argv) != 3:
    sys.exit("usage: gen-version.py <dir> <tag>")

d, tag = sys.argv[1], sys.argv[2]
version = tag[1:] if tag.startswith("v") else tag
files = [
    ("macOS", "Snet-latest-mac.dmg"),
    ("Windows", "Snet-latest-win.exe"),
    ("Android", "Snet-latest-android.apk"),
]


def info(name):
    path = os.path.join(d, name)
    data = open(path, "rb").read()
    return {"file": name, "size": len(data), "sha256": hashlib.sha256(data).hexdigest()}


meta = {label: info(name) for label, name in files}
payload = {"tag": tag, "version": version, "files": meta}

with open(os.path.join(d, "SHA256SUMS"), "w", encoding="utf-8") as f:
    for label, name in files:
        f.write("%s  %s\n" % (meta[label]["sha256"], name))

with open(os.path.join(d, "version.json"), "w", encoding="utf-8") as f:
    json.dump(payload, f, ensure_ascii=False, indent=2)

print(json.dumps(payload, ensure_ascii=False, indent=2))
