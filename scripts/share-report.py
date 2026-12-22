#!/usr/bin/env python3
"""Print a CSV of every SMB share and NFS export with its filesystem and storage pool.

Python equivalent of share-report.sh; uses only the standard library.
"""

import json
import subprocess
import sys


def list_items(resource):
    """Run "hnasctl <resource> list"; its warnings and errors go straight to stderr."""
    try:
        res = subprocess.run(
            ["hnasctl", resource, "list", "-o", "ndjson"],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
        )
    except OSError as err:
        sys.exit(f"share-report: cannot run hnasctl: {err}")
    if res.returncode != 0:
        sys.exit(res.returncode if res.returncode > 0 else 1)
    return [json.loads(line) for line in res.stdout.split(b"\n") if line.strip()]


def first(*values, default=None):
    """Return the first value that is not None."""
    return next((v for v in values if v is not None), default)


def index_by(items, keys):
    """Map every ID an item is known by to that item; the first item wins."""
    index = {}
    for item in items:
        for key in keys:
            if item.get(key) is not None:
                index.setdefault(str(item[key]), item)
    return index


def csv_field(value):
    # The csv module cannot leave missing values unquoted while quoting all strings.
    if value is None:
        return ""
    if isinstance(value, str):
        return '"' + value.replace('"', '""') + '"'
    return str(value)


def main():
    pools = index_by(list_items("pools"), ["storagePoolId", "spanId", "objectId", "id"])
    filesystems = index_by(list_items("fs"), ["objectId", "filesystemId", "id"])
    shares = list_items("shares")
    exports = list_items("exports")

    def row(kind, s):
        fs = filesystems.get(str(s.get("filesystemId")), {})
        pool_id = first(fs.get("storagePoolId"), fs.get("spanId"))
        pool = pools.get(str(pool_id), {})
        return [
            kind,
            first(s.get("name"), s.get("shareName"), s.get("exportName")),
            first(s.get("virtualServerId"), s.get("evsId")),
            first(s.get("path"), s.get("filesystemPath"), s.get("exportPath")),
            first(fs.get("label"), fs.get("name"), s.get("filesystemLabel"),
                  s.get("filesystemId"), default="unknown"),
            first(pool.get("label"), pool.get("name"), fs.get("spanLabel"),
                  pool_id, default="unknown"),
        ]

    rows = [["TYPE", "NAME", "EVS", "PATH", "FILESYSTEM", "STORAGE POOL"]]
    rows += [row("SMB", s) for s in shares]
    rows += [row("NFS", e) for e in exports]
    text = "".join(",".join(map(csv_field, r)) + "\n" for r in rows)
    # Bytes keep UTF-8 and "\n" endings whatever the locale or platform.
    sys.stdout.buffer.write(text.encode("utf-8"))


if __name__ == "__main__":
    main()
