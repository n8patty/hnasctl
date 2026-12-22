#!/usr/bin/env python3
"""Print a CSV of every storage pool with its EVSs, filesystems, SMB shares and NFS exports.

There is one row per share or export. Filesystems without any, and storage
pools without filesystems, still get a row, with the missing columns empty.
Uses only the standard library.
"""

import csv
import json
import subprocess
import sys

HEADERS = [
    "EVS NAME",
    "STORAGE POOL",
    "POOL CAPACITY",
    "POOL USED",
    "POOL % USED",
    "FILESYSTEM",
    "FS MOUNT STATUS",
    "FS OBJECT REPLICATION TARGET",
    "FS CAPACITY",
    "FS USED",
    "FS % USED",
    "SHARE/EXPORT",
    "TYPE",
    "EXPOSED TO",
]


def run_list(resource, output_format):
    """Run "hnasctl <resource> list"; its warnings and errors go straight to stderr."""
    try:
        res = subprocess.run(
            ["hnasctl", resource, "list", "-o", output_format],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
        )
    except OSError as err:
        sys.exit(f"share-report: cannot run hnasctl: {err}")
    if res.returncode != 0:
        sys.exit(res.returncode if res.returncode > 0 else 1)
    return res.stdout


def list_items(resource):
    lines = run_list(resource, "ndjson").split(b"\n")
    return [json.loads(line) for line in lines if line.strip()]


def list_raw_filesystems():
    """List filesystems as HNAS returned them, with fields that ndjson leaves out."""
    body = json.loads(run_list("fs", "json-compact"))
    if isinstance(body, dict):
        body = next((v for v in body.values() if isinstance(v, list)), [])
    return body or []


def first(item, *keys):
    """Return the first of the item's fields that is present and not empty."""
    return next((item[k] for k in keys if item.get(k) not in (None, "")), None)


def index_by(items, *keys):
    """Map IDs to items. Earlier keys take precedence over later ones."""
    index = {}
    for key in keys:
        for item in items:
            if item.get(key) not in (None, ""):
                index.setdefault(str(item[key]), item)
    return index


def human_bytes(n):
    """Format a byte count the way hnasctl does, e.g. 1.50 TiB."""
    if n < 1024:
        return f"{n} B"
    value = float(n)
    for unit in ("B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"):
        if value < 1024 or unit == "EiB":
            break
        value /= 1024
    return f"{value:.1f} {unit}" if value >= 100 else f"{value:.2f} {unit}"


def capacity_and_usage(item):
    """Return e.g. ["10.00 TiB", "2.50 TiB", "25.0%"]; unknown values are empty."""
    total = first(item, "totalCapacity", "capacity") or 0
    used = item.get("usedCapacity")
    # hnasctl can leave out a zero, so either of used and free may be missing.
    free = item.get("freeCapacity") or item.get("availableCapacity")
    if free is None:
        free = item.get("freeCapacity")
    if used is None and free is not None and total:
        used = max(total - free, 0)

    percent = item.get("usedPercent")
    if not percent and used is not None and total:
        percent = used * 100 / total

    return [
        human_bytes(total) if total else "",
        "" if used is None else human_bytes(used),
        "" if percent is None else f"{percent:.1f}%",
    ]


def mount_status(fs):
    """Return the filesystem's mount status, e.g. MOUNTED; empty if not reported."""
    if first(fs, "mountStatus"):
        return fs["mountStatus"]
    if fs.get("mounted") is not None:
        return "MOUNTED" if fs["mounted"] else "NOT_MOUNTED"
    return first(fs, "status") or ""


def replication_target(raw_fs):
    """Return yes or no, or empty if HNAS did not report it."""
    value = raw_fs.get("isObjectReplicationTarget")
    return "" if value is None else "yes" if value is True else "no"


def exposed_to(share):
    """Return the hosts allowed to connect, on one line."""
    access = first(share.get("settings") or {}, "accessConfig") or first(
        share, "accessConfig", "accessConfiguration"
    )
    return ", ".join((access or "").split("\n")).strip() or "(no host list set)"


def build_rows(evss, pools, filesystems, raw_filesystems, shares):
    """shares is a list of (type, share) pairs."""
    evs_index = index_by(evss, "virtualServerId", "evsId", "objectId", "id")
    pool_index = index_by(pools, "storagePoolId", "spanId", "objectId", "id")
    fs_index = index_by(filesystems, "objectId", "filesystemId", "id")
    raw_fs_index = index_by(raw_filesystems, "objectId", "filesystemId", "id")

    def evs_name(item):
        evs_id = first(item, "virtualServerId", "evsId")
        evs = evs_index.get(str(evs_id), {})
        return first(evs, "name", "label") or first(item, "evsName") or evs_id or ""

    # Group by object identity, so an item known by several IDs is listed once.
    pool_filesystems = {}
    stray_filesystems = []
    for fs in filesystems:
        pool = pool_index.get(str(first(fs, "storagePoolId", "spanId")))
        if pool is None:
            stray_filesystems.append(fs)
        else:
            pool_filesystems.setdefault(id(pool), []).append(fs)

    fs_shares = {}
    stray_shares = []
    for kind, share in shares:
        fs = fs_index.get(str(share.get("filesystemId")))
        if fs is None:
            stray_shares.append((kind, share))
        else:
            fs_shares.setdefault(id(fs), []).append((kind, share))

    def share_columns(kind, share):
        return [first(share, "name", "shareName", "exportName") or "", kind, exposed_to(share)]

    def filesystem_rows(pool_columns, fs):
        fs_columns = [first(fs, "label", "name", "objectId", "filesystemId", "id") or "unknown"]
        raw_fs = raw_fs_index.get(str(first(fs, "objectId", "filesystemId", "id")), {})
        fs_columns += [mount_status(fs), replication_target(raw_fs), *capacity_and_usage(fs)]
        entries = [share_columns(*s) for s in fs_shares.get(id(fs), [])] or [["", "", ""]]
        return [[evs_name(fs), *pool_columns, *fs_columns, *entry] for entry in entries]

    rows = []
    for pool in pools:
        name = first(pool, "label", "name", "storagePoolId", "spanId", "objectId", "id")
        pool_columns = [name or "unknown", *capacity_and_usage(pool)]
        members = pool_filesystems.get(id(pool), [])
        for fs in members:
            rows += filesystem_rows(pool_columns, fs)
        if not members:
            rows.append(["", *pool_columns] + [""] * 9)

    # Keep anything whose pool or filesystem was not listed, instead of hiding it.
    for fs in stray_filesystems:
        pool_name = first(fs, "spanLabel", "storagePoolId", "spanId") or "unknown"
        rows += filesystem_rows([pool_name, "", "", ""], fs)
    for kind, share in stray_shares:
        fs_name = first(share, "filesystemLabel", "filesystemId") or "unknown"
        rows.append([evs_name(share), "unknown", "", "", "", fs_name, "", "", "", "", "",
                     *share_columns(kind, share)])
    return rows


def main():
    evss = list_items("evs")
    pools = list_items("pools")
    filesystems = list_items("fs")
    raw_filesystems = list_raw_filesystems()
    shares = [("SMB", s) for s in list_items("shares")]
    shares += [("NFS", e) for e in list_items("exports")]

    sys.stdout.reconfigure(encoding="utf-8", newline="\n")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(HEADERS)
    writer.writerows(build_rows(evss, pools, filesystems, raw_filesystems, shares))


if __name__ == "__main__":
    main()
