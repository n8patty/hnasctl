#!/usr/bin/env python3
"""Generate INSERT statements for the nas_* tables in sandb.

Data comes from HNAS through hnasctl, for every saved profile or just
HNAS_PROFILE. By default the SQL is for the NAS-only tables:

    sandb/scripts/load_nas_schema.sh nas.sdb
    ./nas-inserts.py > nas.sql
    sandb -db nas.sdb -f nas.sql

HNAS does not know the site, the backing block array, the SMU and admin
addresses, or the LDEV behind each system drive. Those columns are NULL unless
a settings file gives them:

    ./nas-inserts.py --init-settings > nas-settings.json   # then replace nulls
    ./nas-inserts.py --settings nas-settings.json > nas.sql

Any null can be left as it is. The sites, block arrays and block volumes named
in the file must already be in the database, or the load fails. Running
--init-settings with --settings keeps the values already filled in.

Add --full-schema to write for 01_load_hitachi_schema.sh instead. There, all
of those values are required, and so is each EVS's VLAN ID.

Rows that lack a required value are left out, along with the rows that depend
on them. Each one is listed on stderr and at the end of the SQL, and the exit
code is 1. Columns HNAS does not report but the schema has a default for are
omitted, so they get that default. All inserts are in one transaction: loading
the same cluster twice fails and changes nothing.
Uses only the standard library.
"""

import argparse
import json
import os
import subprocess
import sys
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from urllib.parse import quote

# These override every profile, so they would send all requests to one cluster,
# or one cluster's key to the others.
PROFILE_OVERRIDES = ("HNAS_ENDPOINT", "HNAS_API_KEY")
MAX_PARALLEL_CLUSTERS = 8

# The schema's *_gb and *_tb columns use 1024-based units.
MIB, GIB, TIB = 2**20, 2**30, 2**40
MAX_INTEGER = 2**63 - 1

TABLES = [
    "nas_cluster", "nas_evs", "nas_storage_pool", "nas_system_drive", "nas_filesystem",
    "nas_vvol", "nas_quota", "nas_cifs_share", "nas_nfs_export",
]

NODE_STATUS = {"ONLINE": "ONLINE", "OK": "ONLINE", "UP": "ONLINE", "HEALTHY": "ONLINE",
               "OFFLINE": "OFFLINE", "DOWN": "OFFLINE"}
EVS_STATUS = {"ONLINE": "ONLINE", "ENABLED": "ONLINE", "OK": "ONLINE",
              "OFFLINE": "OFFLINE", "DISABLED": "OFFLINE", "FAILED_OVER": "FAILED_OVER"}
POOL_STATUS = {"HEALTHY": "HEALTHY", "OK": "HEALTHY", "NORMAL": "HEALTHY", "ONLINE": "HEALTHY",
               "WARNING": "WARNING", "DEGRADED": "DEGRADED", "UNHEALTHY": "DEGRADED",
               "OFFLINE": "OFFLINE"}
DRIVE_STATUS = {"HEALTHY": "HEALTHY", "OK": "HEALTHY", "ONLINE": "HEALTHY",
                "DEGRADED": "DEGRADED", "OFFLINE": "OFFLINE", "DENIED": "DENIED"}
FS_STATUS = {"MOUNTED": "MOUNTED", "UNMOUNTED": "UNMOUNTED", "NOT_MOUNTED": "UNMOUNTED",
             "READ_ONLY": "READ_ONLY", "OFFLINE": "OFFLINE"}
CACHING = {"MANUAL_CACHING_DOCS": "MANUAL", "AUTO_CACHING_DOCS": "AUTO_DOC",
           "AUTO_CACHING_PROGS": "AUTO_PROG", "NO_CACHING": "NONE"}


class ClusterError(Exception):
    pass


class LeftOut(Exception):
    """A row cannot be written because a required value is missing."""


class Sql(str):
    """An SQL expression, as opposed to a string value."""


def log(message, cluster=""):
    prefix = f"[{cluster}] " if cluster else ""
    sys.stderr.write(f"{prefix}{message}\n")


# --- Reading from HNAS ---


def run_hnasctl(profile, args, stdin=""):
    command = ["hnasctl"]
    env = dict(os.environ)
    if profile:
        command.append(f"--profile={profile}")
        for name in PROFILE_OVERRIDES:
            env.pop(name, None)
    try:
        return subprocess.run([*command, *args], env=env, input=stdin,
                              capture_output=True, encoding="utf-8")
    except OSError as err:
        sys.exit(f"nas-inserts: cannot run hnasctl: {err}")


def find_profiles():
    """Return the profiles to read; [""] means hnasctl's default settings."""
    selected = os.environ.get("HNAS_PROFILE", "").strip()
    if selected:
        log(f"nas-inserts: HNAS_PROFILE is set, so only {selected} is read")
        profiles = [selected]
    else:
        res = run_hnasctl("", ["config", "list", "-o", "quiet"])
        if res.returncode != 0:
            sys.exit(f"nas-inserts: cannot list profiles: {res.stderr.strip()}")
        profiles = [name for name in res.stdout.split("\n") if name]
    ignored = [name for name in PROFILE_OVERRIDES if os.environ.get(name)]
    if profiles and ignored:
        log(f"nas-inserts: ignoring {' and '.join(ignored)}; using saved profiles")
    return profiles or [""]


def get_all(profile, paths):
    """GET every path concurrently; return one result per path, in order."""
    if not paths:
        return []
    requests = "".join(json.dumps({"method": "GET", "path": p}) + "\n" for p in paths)
    res = run_hnasctl(profile, ["batch", "-o", "ndjson"], requests)
    # The exit code is 1 when any request failed, but the others are still usable.
    results = [json.loads(line) for line in res.stdout.split("\n") if line.strip()]
    if len(results) != len(paths):
        raise ClusterError(res.stderr.strip() or "hnasctl batch returned no results")
    return results


def not_found(result):
    # Older hnasctl versions give the status only in the error text.
    return result.get("status_code") == 404 or "API error 404 " in (result.get("error") or "")


def items_of(result):
    """Return the list in a response such as {"filesystems": [...]}."""
    body = result.get("body")
    if isinstance(body, dict):
        body = next((v for v in body.values() if isinstance(v, list)), [])
    return [item for item in body or [] if isinstance(item, dict)]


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


def number(value):
    """Return an int, or None if value is not a number."""
    if isinstance(value, bool) or value is None:
        return None
    try:
        return int(value)
    except (TypeError, ValueError, OverflowError):
        try:
            return int(float(value))
        except (TypeError, ValueError, OverflowError):
            return None


def used_bytes(item):
    used = number(item.get("usedCapacity"))
    if used is not None:
        return used
    total = number(first(item, "totalCapacity", "capacity"))
    free = number(first(item, "freeCapacity", "availableCapacity"))
    return None if total is None or free is None else max(total - free, 0)


# --- Writing SQL ---


def literal(value):
    if isinstance(value, Sql):
        return str(value)
    if value is None:
        return "NULL"
    if isinstance(value, bool):
        return "TRUE" if value else "FALSE"
    if isinstance(value, (int, float)):
        return repr(value)
    return "'" + str(value).replace("'", "''") + "'"


def lookup(column, table, **where):
    conditions = " AND ".join(f"{name} = {literal(value)}" for name, value in where.items())
    return Sql(f"(SELECT {column} FROM {table} WHERE {conditions})")


def link(column, table, **where):
    """Like lookup, but the load fails if there is no such row, instead of storing NULL."""
    return Sql(f"COALESCE({lookup(column, table, **where)}, -1)")


def require(value, what):
    if value in (None, ""):
        raise LeftOut(f"no {what}")
    return value


def positive(value, what):
    value = number(value)
    if value is None or value <= 0:
        raise LeftOut(f"no valid {what}")
    if value > MAX_INTEGER:
        raise LeftOut(f"{what} {value} is too large for the database")
    return value


class Converter:
    """Turns one cluster's data into INSERT statements."""

    def __init__(self, profile, settings, full_schema):
        self.profile = profile
        self.full_schema = full_schema
        self.settings = settings
        self.inserts = {table: [] for table in TABLES}
        self.left_out = []
        self.notes = Counter()

    # Reading

    def read(self):
        """Fetch the cluster, EVSs, pools, drives and filesystems."""
        paths = ["nodes", "virtual-servers", "storage-pools", "system-drives", "filesystems",
                 "file-devices"]
        results = get_all(self.profile, [f"/storage/{p}" for p in paths])
        if not results[2]["ok"] and not_found(results[2]):
            results[2] = get_all(self.profile, ["/storage/spans"])[0]
        for path, result in zip(paths[:5], results):
            if not result["ok"]:
                raise ClusterError(f"cannot read {path}: {result.get('error')}")
        self.nodes, self.evss, self.pools, self.drives, self.filesystems = map(
            items_of, results[:5])
        # The schema has no place for these: EVS numbers start at 1, and a drive
        # must belong to a pool.
        self.skip("evss", "administration EVS (number 0)",
                  lambda e: number(first(e, "virtualServerId", "evsId")) == 0)
        self.skip("drives", "system drive that is in no storage pool",
                  lambda d: first(d, "storagePoolId", "spanId") is None)

        device = results[5].get("body")
        while isinstance(device, dict) and len(device) == 1:
            device = next(iter(device.values()))
        if isinstance(device, list):
            device = device[0] if device else None
        self.device = device if isinstance(device, dict) else {}

    def skip(self, attribute, what, condition):
        items = getattr(self, attribute)
        kept = [item for item in items if not condition(item)]
        if len(kept) < len(items):
            self.notes[f"skipped {what}"] += len(items) - len(kept)
        setattr(self, attribute, kept)

    def read_children(self, what, parents, path, missing_ok=False):
        """Fetch a list for each (label, id) parent; yield (index, items)."""
        results = get_all(self.profile, [path.format(quote(str(p[1]), safe="")) for p in parents])
        for i, result in enumerate(results):
            if result["ok"]:
                yield i, items_of(result)
            elif missing_ok and not_found(result):
                self.notes[f"{what}: HNAS returned 404, taken as none"] += 1
            else:
                self.leave_out(f"{what} of {parents[i][0]}", result.get("error"))

    # Reporting

    def leave_out(self, what, reason):
        self.left_out.append(f"{what}: {reason}")

    def mapped(self, column, value, mapping):
        """Translate a value to the schema's wording; None selects the default."""
        if value in (None, ""):
            self.notes[f"{column} not reported by HNAS; using the schema default"] += 1
            return None
        result = mapping.get(str(value).upper().replace(" ", "_").replace("-", "_"))
        if result is None:
            self.notes[f"{column} {value!r} not recognised; using the schema default"] += 1
        return result

    def insert(self, table, required, optional=None):
        """optional holds columns that are omitted when None, to get the schema default."""
        row = dict(required)
        row.update({k: v for k, v in (optional or {}).items() if v is not None})
        self.inserts[table].append(
            f"INSERT INTO {table} ({', '.join(row)})\n"
            f"VALUES ({', '.join(literal(v) for v in row.values())});")

    # Converting

    def setting(self, group, name):
        return (self.settings.get(group) or {}).get(name) or {}

    @staticmethod
    def evs_name(evs):
        return first(evs, "name", "label") or f"EVS {first(evs, 'virtualServerId', 'evsId')}"

    @staticmethod
    def pool_name(pool):
        return first(pool, "label", "name") or str(first(pool, "storagePoolId", "spanId"))

    @staticmethod
    def drive_number(drive):
        return first(drive, "systemDriveId", "id", "objectId")

    def cluster_name(self):
        return (self.settings.get("cluster_name")
                or next((n["clusterName"] for n in self.nodes if n.get("clusterName")), None)
                or first(self.device, "clusterName", "name")
                or self.profile or "default")

    def convert(self, evs_names, fs_names):
        """evs_names and fs_names hold names used so far.

        They must be unique across clusters in the full schema, and within each
        cluster in the NAS-only one.
        """
        if not self.full_schema:
            evs_names, fs_names = set(), set()
        settings = self.settings
        name = self.cluster_name()
        try:
            self.convert_cluster(name)
        except LeftOut as err:
            self.leave_out(f"cluster {name} and everything in it", err)
            return
        cluster_id = lookup("cluster_id", "nas_cluster", cluster_name=name)

        fs_index = index_by(self.filesystems, "objectId", "filesystemId", "id")
        cifs, nfs = self.read_shares()
        evs_ids = self.convert_evss(cluster_id, cifs, nfs, evs_names)
        pool_ids = self.convert_pools(cluster_id, settings)
        self.convert_drives(cluster_id, pool_ids)
        fs_ids = self.convert_filesystems(cluster_id, evs_ids, pool_ids, fs_names)
        vvols = self.convert_vvols(cluster_id, fs_ids)
        self.convert_quotas(cluster_id, fs_ids, vvols)
        self.convert_cifs(cluster_id, cifs, fs_index, evs_ids, fs_ids, vvols)
        self.convert_nfs(cluster_id, nfs, fs_index, evs_ids, fs_ids, vvols)

    def convert_cluster(self, name):
        settings = self.settings
        node = self.nodes[0] if self.nodes else {}
        states = {self.mapped("nas_cluster.status", first(n, "status", "nodeStatus"), NODE_STATUS)
                  for n in self.nodes}
        status = None
        if states == {"ONLINE"} or states == {"OFFLINE"}:
            status = states.pop()
        elif "OFFLINE" in states:
            status = "DEGRADED"
        site_code = self.from_settings(settings.get("site_code"), "site_code")
        self.insert("nas_cluster", {
            "site_id": site_code and link("site_id", "site", site_code=site_code),
            "cluster_name": name,
            "model": require(settings.get("model") or first(node, "model", "hardwareModel")
                             or self.device.get("model"), "model"),
            "node_count": positive(len(self.nodes), "node count"),
            "firmware_version": require(
                settings.get("firmware_version") or first(node, "firmwareVersion", "osVersion")
                or self.device.get("firmwareVersion"), "firmware_version"),
            "smu_ip": self.from_settings(settings.get("smu_ip"), "smu_ip"),
            "admin_ip": self.from_settings(settings.get("admin_ip"), "admin_ip"),
            "backing_array_id": self.array_id(settings.get("backing_array")),
        }, {"status": status})

    def from_settings(self, value, what):
        """Return a value HNAS does not know; only the full schema requires it."""
        if self.full_schema:
            return require(value, f"{what} in the settings file")
        return value or None

    def array_id(self, array_name):
        array_name = self.from_settings(array_name, "backing_array")
        return array_name and link("array_id", "block_array", array_name=array_name)

    def read_shares(self):
        """Return ({evs index: shares}, {evs index: exports})."""
        parents = [(f"EVS {self.evs_name(e)}",
                    first(e, "virtualServerId", "evsId", "objectId", "id")) for e in self.evss]
        cifs = dict(self.read_children("CIFS shares", parents,
                                       "/storage/virtual-servers/{}/cifs"))
        nfs = dict(self.read_children("NFS exports", parents, "/storage/virtual-servers/{}/nfs"))
        return cifs, nfs

    def convert_evss(self, cluster_id, cifs, nfs, used_names):
        """Return {any ID of an EVS: SQL for its evs_id}."""
        ids = {}
        for i, evs in enumerate(self.evss):
            name = self.evs_name(evs)
            extra = self.setting("evs", name)
            serves = [p for p, shares in (("SMB", cifs), ("NFS", nfs)) if shares.get(i)]
            addresses = evs.get("ipAddresses") or evs.get("ipAddress")
            if isinstance(addresses, list):
                addresses = ",".join(str(a) for a in addresses)
            try:
                if name in used_names:
                    raise LeftOut("another EVS already has this name")
                network = {}
                if self.full_schema:
                    vlan_id = positive(extra.get("vlan_id"), "vlan_id in the settings file")
                    if vlan_id > 4094:
                        raise LeftOut(f"vlan_id {vlan_id} is not between 1 and 4094")
                    network = {"vlan_id": vlan_id, "ad_domain": extra.get("ad_domain") or None}
                self.insert("nas_evs", {
                    "cluster_id": cluster_id,
                    "evs_number": positive(first(evs, "virtualServerId", "evsId"), "EVS number"),
                    "evs_name": name,
                    "service_ip": require(extra.get("service_ip") or addresses, "service_ip"),
                    **network,
                    "protocols": extra.get("protocols") or ",".join(serves) or "NONE",
                }, {"status": self.mapped("nas_evs.status", first(
                    evs, "status", "onlineStatus", "adminStatus"), EVS_STATUS)})
            except LeftOut as err:
                self.leave_out(f"EVS {name}", err)
                continue
            used_names.add(name)
            sql = lookup("evs_id", "nas_evs", cluster_id=cluster_id, evs_name=name)
            for key in ("objectId", "id", "evsId", "virtualServerId"):
                if evs.get(key) not in (None, ""):
                    ids[str(evs[key])] = sql
        return ids

    def convert_pools(self, cluster_id, settings):
        """Return {any ID of a pool: (SQL for its pool_id, array name)}."""
        ids = {}
        seen = set()
        pool_index = index_by(self.pools, "storagePoolId", "spanId", "objectId", "id")

        def members(pool, items):
            return [i for i in items
                    if pool_index.get(str(first(i, "storagePoolId", "spanId"))) is pool]

        for pool in self.pools:
            name = self.pool_name(pool)
            extra = self.setting("pools", name)
            array = extra.get("backing_array") or settings.get("backing_array")
            filesystems = members(pool, self.filesystems)
            tier = extra.get("tier_class") or pool.get("tier")
            if not tier and isinstance(pool.get("isTiered"), bool):
                tier = "TIERED" if pool["isTiered"] else "UNTIERED"
            health = first(pool, "health", "status")
            if health is None and isinstance(pool.get("isHealthy"), bool):
                health = "HEALTHY" if pool["isHealthy"] else "DEGRADED"
            chunk = (number(pool.get("chunkSize")) or 0) // MIB
            try:
                if name in seen:
                    raise LeftOut("another pool in this cluster already has this name")
                capacity = positive(first(pool, "totalCapacity", "capacity"), "capacity")
                # HNAS counts pool space as used once a filesystem is given it.
                allocated = used_bytes(pool)
                if allocated is None:
                    raise LeftOut("no used or free capacity")
                used = min(sum(used_bytes(fs) or 0 for fs in filesystems), capacity)
                span_id = require(extra.get("span_instance_id")
                                  or first(pool, "storagePoolId", "spanId", "id"),
                                  "span_instance_id")
                # HNAS pool IDs are unsigned 64-bit, which the full schema's INTEGER
                # column cannot always hold. The NAS-only schema stores them as text.
                span_id = (positive(span_id, "span_instance_id") if self.full_schema
                           else str(span_id))
                self.insert("nas_storage_pool", {
                    "cluster_id": cluster_id,
                    "span_name": name,
                    "span_instance_id": span_id,
                    "backing_array_id": self.array_id(array),
                    "tier_class": require(tier, "tier_class") if self.full_schema else tier or None,
                    "sd_count": positive(
                        extra.get("sd_count") or pool.get("systemDriveCount")
                        or len(members(pool, self.drives)), "sd_count"),
                    "capacity_tb": capacity / TIB,
                    "allocated_tb": min(allocated, capacity) / TIB,
                    "used_tb": used / TIB,
                    "free_tb": (capacity - used) / TIB,
                }, {
                    "chunk_size_mb": chunk or None,
                    "status": self.mapped("nas_storage_pool.status", health, POOL_STATUS),
                })
            except LeftOut as err:
                self.leave_out(f"storage pool {name}", err)
                continue
            seen.add(name)
            sql = lookup("pool_id", "nas_storage_pool", cluster_id=cluster_id, span_name=name)
            for key in ("id", "objectId", "spanId", "storagePoolId"):
                if pool.get(key) not in (None, ""):
                    ids[str(pool[key])] = (sql, array)
        return ids

    def convert_drives(self, cluster_id, pool_ids):
        ldevs = self.settings.get("system_drives") or {}
        for drive in self.drives:
            sd_number = self.drive_number(drive)
            status = first(drive, "status")
            if drive.get("isAccessAllowed") is False:
                status = "DENIED"
            try:
                parent = pool_ids.get(str(first(drive, "storagePoolId", "spanId")))
                if parent is None:
                    raise LeftOut("it is not in a storage pool that was written")
                pool_id, array = parent
                if number(sd_number) is None:
                    raise LeftOut("no drive number")
                array_id = self.array_id(array)
                ldev = self.from_settings(ldevs.get(str(sd_number)), "LDEV")
                if ldev and not array_id:
                    raise LeftOut("its LDEV is in the settings file, but not its backing_array")
                self.insert("nas_system_drive", {
                    "cluster_id": cluster_id,
                    "pool_id": pool_id,
                    "sd_number": number(sd_number),
                    "array_id": array_id,
                    "volume_id": ldev and link("volume_id", "block_volume",
                                               array_id=array_id, ldev_hex=ldev),
                    "capacity_gb": positive(drive.get("capacity"), "capacity") / GIB,
                }, {"access_status": self.mapped(
                    "nas_system_drive.access_status", status, DRIVE_STATUS)})
            except LeftOut as err:
                self.leave_out(f"system drive {sd_number}", err)

    def convert_filesystems(self, cluster_id, evs_ids, pool_ids, used_names):
        """Return {id(filesystem): (filesystem, SQL for fs_id, SQL for evs_id)}."""
        ids = {}
        for fs in self.filesystems:
            name = first(fs, "label", "name")
            block_size = (number(fs.get("blockSize")) or 0) // 1024
            status = first(fs, "mountStatus")
            if status is None and isinstance(fs.get("mounted"), bool):
                status = "MOUNTED" if fs["mounted"] else "UNMOUNTED"
            status = self.mapped("nas_filesystem.status", status or first(fs, "status"), FS_STATUS)
            if status == "MOUNTED" and (fs.get("isReadOnly") or fs.get("readOnly")):
                status = "READ_ONLY"
            dedup = first(fs, "isDedupeEnabled", "dedupEnabled")
            target = fs.get("isObjectReplicationTarget")
            if self.full_schema or not isinstance(target, bool):
                target = None  # the full schema has no column for it
            try:
                require(name, "label")
                if name in used_names:
                    raise LeftOut("another filesystem already has this name")
                evs_id = evs_ids.get(str(first(fs, "virtualServerId", "evsId")))
                if evs_id is None:
                    raise LeftOut("its EVS was not written")
                pool_id = pool_ids.get(str(first(fs, "storagePoolId", "spanId")))
                if pool_id is None:
                    raise LeftOut("its storage pool was not written")
                capacity = positive(first(fs, "totalCapacity", "capacity"), "capacity")
                used = used_bytes(fs)
                if used is None:
                    raise LeftOut("no used or free capacity")
                self.insert("nas_filesystem", {
                    "cluster_id": cluster_id,
                    "evs_id": evs_id,
                    "pool_id": pool_id[0],
                    "fs_name": name,
                    "capacity_tb": capacity / TIB,
                    "used_tb": min(used, capacity) / TIB,
                }, {
                    "block_size_kb": block_size if block_size in (4, 32) else None,
                    "dedup_enabled": dedup if isinstance(dedup, bool) else None,
                    "object_replication_target": target,
                    "status": status,
                })
            except LeftOut as err:
                self.leave_out(f"filesystem {name or first(fs, 'objectId', 'filesystemId')}", err)
                continue
            used_names.add(name)
            ids[id(fs)] = (fs, lookup(
                "fs_id", "nas_filesystem", cluster_id=cluster_id, fs_name=name), evs_id)
        return ids

    def convert_vvols(self, cluster_id, fs_ids):
        """Return {id(filesystem): [(path, name, SQL for vvol_id, HNAS ID)]}."""
        written = list(fs_ids.values())
        parents = [(f"filesystem {first(fs, 'label', 'name')}",
                    first(fs, "objectId", "filesystemId", "id")) for fs, _, _ in written]
        vvols = {}
        for i, items in self.read_children("virtual volumes", parents,
                                           "/storage/filesystems/{}/virtual-volumes"):
            fs, fs_id, evs_id = written[i]
            seen = set()
            for vvol in items:
                name = first(vvol, "name", "virtualVolumeName")
                path = first(vvol, "filesystemPath", "path")
                try:
                    require(name, "name")
                    if name in seen:
                        raise LeftOut("another one in this filesystem already has this name")
                    self.insert("nas_vvol", {
                        "cluster_id": cluster_id, "evs_id": evs_id, "fs_id": fs_id,
                        "vvol_name": name, "root_path": require(path, "path"),
                    })
                except LeftOut as err:
                    self.leave_out(f"virtual volume {name} in {parents[i][0]}", err)
                    continue
                seen.add(name)
                vvols.setdefault(id(fs), []).append((
                    normal_path(path), name,
                    lookup("vvol_id", "nas_vvol", fs_id=fs_id, vvol_name=name),
                    first(vvol, "objectId", "virtualVolumeId", "id")))
        return vvols

    def convert_quotas(self, cluster_id, fs_ids, vvols):
        seen = set()

        def convert(quota, fs_id, evs_id, vvol):
            quota_key = first(quota, "objectId", "quotaObjectId", "quotaId", "id")
            if quota_key is not None and quota_key in seen:
                return
            seen.add(quota_key)
            self.convert_quota(cluster_id, quota, fs_id, evs_id, vvol)

        owners = [(fs_id, evs_id, vvol) for key, (_, fs_id, evs_id) in fs_ids.items()
                  for vvol in vvols.get(key, []) if vvol[3] is not None]
        for i, items in self.read_children(
                "virtual volume quotas", [(f"virtual volume {o[2][1]}", o[2][3]) for o in owners],
                "/storage/virtual-volumes/{}/quotas", missing_ok=True):
            for quota in items:
                convert(quota, *owners[i])

        owners = list(fs_ids.values())
        parents = [(f"filesystem {first(fs, 'label', 'name')}",
                    first(fs, "objectId", "filesystemId", "id")) for fs, _, _ in owners]
        for i, items in self.read_children("filesystem quotas", parents,
                                           "/storage/filesystems/{}/quotas", missing_ok=True):
            fs, fs_id, evs_id = owners[i]
            by_id = {str(v[3]): v for v in vvols.get(id(fs), [])}
            for quota in items:
                convert(quota, fs_id, evs_id, by_id.get(str(quota.get("virtualVolumeId"))))

    def convert_quota(self, cluster_id, quota, fs_id, evs_id, vvol):
        details = quota.get("quota") or quota
        disk = details.get("diskUsageThreshold") or {}
        files = details.get("fileCountThreshold") or {}
        kind = str(first(quota, "targetType", "type") or ("VIRTUAL_VOLUME" if vvol else ""))
        kind = kind.upper()
        target = first(quota, "targetName", "target")
        if kind == "VIRTUAL_VOLUME" and vvol:
            target = vvol[1]
        elif kind in ("DEFAULT_USER", "DEFAULT_GROUP"):
            target = target or "*"
        try:
            if kind not in ("VIRTUAL_VOLUME", "USER", "GROUP", "DEFAULT_USER", "DEFAULT_GROUP"):
                raise LeftOut(f"unknown quota type {kind!r}")
            limit = positive(disk.get("limit") or first(quota, "hardLimit", "limit", "softLimit"),
                             "disk usage limit")
            used = max(number(first(details, "diskUsage", "usage", "usedCapacity")) or 0, 0)
            percents = [number(disk.get(k)) or 0 for k in ("reset", "warning", "severe")]
            if not 0 < percents[0] < percents[1] < percents[2] <= 100:
                self.notes["nas_quota thresholds unset or out of order; using the defaults"] += 1
                percents = [None] * 3
            _, warning, severe = (p if p else d for p, d in zip(percents, (75, 80, 90)))
            percent_used = used * 100 / limit
            file_warning = number(files.get("warning"))
            hard = disk.get("isHard")
            log_events = details.get("logEvent")
            self.insert("nas_quota", {
                "cluster_id": cluster_id, "evs_id": evs_id, "fs_id": fs_id,
                "vvol_id": vvol[2] if vvol else None,
                "quota_type": kind,
                "target_name": require(target, "target name"),
                "usage_limit_gb": limit / GIB,
                "used_gb": used / GIB,
                "file_count_limit": max(number(files.get("limit")) or 0, 0),
                "file_count_used": max(number(details.get("fileCount")) or 0, 0),
                "status": ("EXCEEDED" if percent_used >= 100 else
                           "SEVERE" if percent_used >= severe else
                           "WARNING" if percent_used >= warning else "OK"),
            }, {
                "usage_reset_pct": percents[0],
                "usage_warning_pct": percents[1],
                "usage_severe_pct": percents[2],
                "file_count_warning_pct":
                    file_warning if file_warning and 1 <= file_warning <= 100 else None,
                "hard_limit_enforced": hard if isinstance(hard, bool) else None,
                "log_events": log_events if isinstance(log_events, bool) else None,
            })
        except LeftOut as err:
            self.leave_out(f"{kind or 'unknown'} quota for {target}", err)

    def share_rows(self, what, by_evs, fs_index, evs_ids, fs_ids, vvols, name_keys):
        """Yield (share, common columns, name, path) for each share that can be written."""
        for i, shares in by_evs.items():
            evs = self.evss[i]
            evs_id = evs_ids.get(str(first(evs, "virtualServerId", "evsId", "objectId", "id")))
            seen = set()
            for share in shares:
                name = first(share, *name_keys)
                try:
                    require(name, "name")
                    if evs_id is None:
                        raise LeftOut(f"EVS {self.evs_name(evs)} was not written")
                    if name in seen:
                        raise LeftOut("another one on this EVS already has this name")
                    fs = fs_index.get(str(share.get("filesystemId")))
                    if id(fs) not in fs_ids:
                        raise LeftOut("its filesystem was not written")
                    path = require(first(share, "filesystemPath", "path", "exportPath"), "path")
                except LeftOut as err:
                    self.leave_out(f"{what} {name}", err)
                    continue
                seen.add(name)
                yield share, {
                    "evs_id": evs_id,
                    "fs_id": fs_ids[id(fs)][1],
                    "vvol_id": vvol_for(path, vvols.get(id(fs), [])),
                }, name, path

    def convert_cifs(self, cluster_id, cifs, fs_index, evs_ids, fs_ids, vvols):
        rows = list(self.share_rows("CIFS share", cifs, fs_index, evs_ids, fs_ids, vvols,
                                    ("name", "shareName")))
        parents = [(f"CIFS share {name}", first(share, "objectId", "shareId", "id"))
                   for share, _, name, _ in rows]
        permissions = dict(self.read_children(
            "permissions", parents, "/storage/filesystem-shares/cifs/{}/authentications"))
        for i, (share, columns, name, path) in enumerate(rows):
            if i not in permissions:
                continue  # already reported by read_children
            settings = share.get("settings") or share
            abe = settings.get("isABEEnabled")
            symlinks = settings.get("isFollowSymbolicLinks")
            max_users = number(first(settings, "maxConcurrentUsers", "maxUsers"))
            self.insert("nas_cifs_share", {
                "cluster_id": cluster_id, **columns,
                "share_name": name,
                "fs_path": path,
                "comment": settings.get("comment") or None,
                "share_permissions": ";".join(
                    f"{p.get('name')}:{p.get('permission')}" for p in permissions[i]),
            }, {
                # The full schema has no column for it.
                "access_config": None if self.full_schema else access_config(settings),
                "abe_enabled": abe if isinstance(abe, bool) else None,
                "offline_caching": self.mapped(
                    "nas_cifs_share.offline_caching",
                    first(settings, "cacheOption", "cacheMode"), CACHING),
                "show_snapshots": shows_snapshots(settings),
                "follow_symlinks": symlinks if isinstance(symlinks, bool) else None,
                # HNAS uses -1 for unlimited; the schema uses 0.
                "max_users": None if max_users is None else max(max_users, 0),
            })

    def convert_nfs(self, cluster_id, nfs, fs_index, evs_ids, fs_ids, vvols):
        for share, columns, name, path in self.share_rows(
                "NFS export", nfs, fs_index, evs_ids, fs_ids, vvols, ("name", "exportName")):
            settings = share.get("settings") or share
            access = access_config(settings)
            read_cache = settings.get("localReadCacheOption")
            self.insert("nas_nfs_export", {
                "cluster_id": cluster_id, **columns,
                "export_name": name,
                "export_path": path,
                "access_config": access,
            }, {
                "root_squash": False if "no_root_squash" in access else None,
                "show_snapshots": shows_snapshots(settings),
                "read_caching": "DISABLED" not in read_cache.upper() if read_cache else None,
            })

    # Settings template

    def template(self):
        """Return the settings for this cluster, with null for values to fill in."""
        old = self.settings
        new = {**old}
        for key in ("site_code", "backing_array", "smu_ip", "admin_ip"):
            new.setdefault(key, None)
        if self.full_schema:
            new["evs"] = {**(old.get("evs") or {})}
            for evs in self.evss:
                name = self.evs_name(evs)
                new["evs"][name] = {"vlan_id": None, "ad_domain": None,
                                    **self.setting("evs", name)}
        new["system_drives"] = {**(old.get("system_drives") or {})}
        for drive in self.drives:
            new["system_drives"].setdefault(str(self.drive_number(drive)), None)
        return new


def normal_path(path):
    return "/" + str(path).replace("\\", "/").strip("/").casefold()


def vvol_for(path, vvols):
    """Return SQL for the vvol_id of the deepest virtual volume containing path."""
    path = normal_path(path)
    matches = [v for v in vvols if v[0] != "/" and (path + "/").startswith(v[0] + "/")]
    return max(matches, key=lambda v: len(v[0]))[2] if matches else None


def access_config(settings):
    """Return the hosts allowed to connect, on one line; empty if none are set."""
    access = first(settings, "accessConfig", "accessConfiguration") or ""
    return ";".join(access.splitlines())


def shows_snapshots(settings):
    option = settings.get("snapshotOption")
    return str(option).upper().startswith("SHOW") if option else None


def write_sql(converters, problems):
    out = ["-- Generated by hnasctl/scripts/nas-inserts.py", "BEGIN TRANSACTION;"]
    for table in TABLES:
        statements = [s for c in converters for s in c.inserts[table]]
        out.append(f"\n-- {table}: {len(statements)} rows")
        out += statements
    out.append("\nCOMMIT;")
    if problems:
        out.append("\n-- Left out:")
        out += ["-- " + " ".join(p.split()) for p in problems]
    print("\n".join(out))


def main():
    parser = argparse.ArgumentParser(
        description="Generate INSERT statements for sandb's nas_* tables from HNAS.",
        epilog="See the top of this file for details.")
    parser.add_argument("--settings", metavar="FILE",
                        help="JSON file with values HNAS does not know")
    parser.add_argument("--init-settings", action="store_true",
                        help="print a settings file to fill in, instead of SQL")
    parser.add_argument("--full-schema", action="store_true",
                        help="write for 01_load_hitachi_schema.sh; needs --settings")
    args = parser.parse_args()
    if args.full_schema and not args.settings and not args.init_settings:
        parser.error("--full-schema needs --settings; create the file with --init-settings")

    settings = {}
    if args.settings:
        try:
            with open(args.settings, encoding="utf-8") as f:
                settings = json.load(f)
        except (OSError, ValueError) as err:
            sys.exit(f"nas-inserts: cannot read settings: {err}")
        if not isinstance(settings, dict):
            sys.exit("nas-inserts: the settings file must hold a JSON object")

    problems = []

    def problem(message, profile):
        log(message, profile)
        problems.append(f"[{profile or 'default'}] {message}")

    def read(converter):
        try:
            converter.read()
        except (ClusterError, ValueError) as err:
            return str(err)
        return None

    converters = [Converter(p, settings.get(p or "default") or {}, args.full_schema)
                  for p in find_profiles()]
    with ThreadPoolExecutor(MAX_PARALLEL_CLUSTERS) as executor:
        errors = list(executor.map(read, converters))
    for converter, error in zip(converters, errors):
        if error:
            problem(f"cluster left out: {error}", converter.profile)
    converters = [c for c, error in zip(converters, errors) if not error]

    sys.stdout.reconfigure(encoding="utf-8", newline="\n")
    if args.init_settings:
        new = {**settings, **{c.profile or "default": c.template() for c in converters}}
        print(json.dumps(new, indent=2, ensure_ascii=False))
        sys.exit(1 if problems else 0)

    evs_names, fs_names, written = set(), set(), []
    for converter in converters:
        try:
            converter.convert(evs_names, fs_names)
        except (ClusterError, ValueError) as err:
            problem(f"cluster left out: {err}", converter.profile)
            continue
        written.append(converter)
        for message in converter.left_out:
            problem(f"left out {message}", converter.profile)
        for message, count in converter.notes.items():
            log(f"note: {message} ({count}x)", converter.profile)

    write_sql(written, problems)
    sys.stdout.flush()
    if problems:
        log(f"nas-inserts: {len(problems)} items were left out")
        sys.exit(1)


if __name__ == "__main__":
    main()
