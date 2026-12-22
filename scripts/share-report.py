#!/usr/bin/env python3
"""Print a CSV of every storage pool with its EVSs, filesystems, SMB shares and NFS exports.

There is one row per share or export. Filesystems without any, and storage
pools without filesystems, still get a row, with the missing columns empty.

Covers every profile saved with "hnasctl config set". Set HNAS_PROFILE to
report on just one. Without any profiles, HNAS_ENDPOINT and HNAS_API_KEY are
used. If a cluster fails, the others are still reported and the exit code is 1.
Uses only the standard library.
"""

import csv
import json
import os
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor

HEADERS = [
    "CLUSTER",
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


# These override every profile, so they would send all requests to one cluster,
# or one cluster's key to the others.
PROFILE_OVERRIDES = ("HNAS_ENDPOINT", "HNAS_API_KEY")

MAX_PARALLEL_CLUSTERS = 8


class ClusterError(Exception):
    pass


def log(message, cluster=""):
    prefix = f"[{cluster}] " if cluster else ""
    sys.stderr.write(f"{prefix}{message}\n")


class Cluster:
    """Runs hnasctl against one profile, or the default settings if profile is empty."""

    def __init__(self, profile):
        self.profile = profile
        self.args = ["hnasctl"]
        self.env = dict(os.environ)
        if profile:
            self.args.append(f"--profile={profile}")
            for name in PROFILE_OVERRIDES:
                self.env.pop(name, None)

    def run(self, *args):
        try:
            res = subprocess.run(
                [*self.args, *args],
                env=self.env,
                stdin=subprocess.DEVNULL,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
            )
        except OSError as err:
            sys.exit(f"share-report: cannot run hnasctl: {err}")
        for line in res.stderr.decode("utf-8", "replace").splitlines():
            log(line, self.profile)
        if res.returncode != 0:
            raise ClusterError(f"hnasctl {' '.join(args)} failed")
        return res.stdout

    def list_items(self, resource):
        lines = self.run(resource, "list", "-o", "ndjson").split(b"\n")
        return [json.loads(line) for line in lines if line.strip()]

    def list_raw_filesystems(self):
        """List filesystems as HNAS returned them, with fields that ndjson leaves out."""
        body = json.loads(self.run("fs", "list", "-o", "json-compact"))
        if isinstance(body, dict):
            body = next((v for v in body.values() if isinstance(v, list)), [])
        return body or []

    def report(self):
        """Return this cluster's rows, or None if it could not be read."""
        try:
            evss = self.list_items("evs")
            pools = self.list_items("pools")
            filesystems = self.list_items("fs")
            raw_filesystems = self.list_raw_filesystems()
            shares = [("SMB", s) for s in self.list_items("shares")]
            shares += [("NFS", e) for e in self.list_items("exports")]
        except (ClusterError, ValueError) as err:
            log(f"cluster left out of the report: {err}", self.profile)
            return None
        rows = build_rows(evss, pools, filesystems, raw_filesystems, shares)
        return [[self.profile, *row] for row in rows]


def find_profiles():
    """Return the profiles to report on; [""] means hnasctl's default settings."""
    selected = os.environ.get("HNAS_PROFILE", "").strip()
    if selected:
        log(f"share-report: HNAS_PROFILE is set, so only {selected} is reported")
        profiles = [selected]
    else:
        try:
            output = Cluster("").run("config", "list", "-o", "quiet")
        except ClusterError as err:
            sys.exit(f"share-report: {err}")
        profiles = [name for name in output.decode("utf-8").split("\n") if name]
    ignored = [name for name in PROFILE_OVERRIDES if os.environ.get(name)]
    if profiles and ignored:
        log(f"share-report: ignoring {' and '.join(ignored)}; using saved profiles")
    return profiles or [""]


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
    clusters = [Cluster(profile) for profile in find_profiles()]
    with ThreadPoolExecutor(MAX_PARALLEL_CLUSTERS) as executor:
        try:
            reports = list(executor.map(Cluster.report, clusters))
        except KeyboardInterrupt:
            executor.shutdown(wait=False, cancel_futures=True)
            sys.exit(130)

    sys.stdout.reconfigure(encoding="utf-8", newline="\n")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(HEADERS)
    for rows in reports:
        writer.writerows(rows or [])
    sys.stdout.flush()
    if None in reports:
        sys.exit(1)


if __name__ == "__main__":
    main()
