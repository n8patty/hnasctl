#!/usr/bin/env python3
"""Find SMB shares and NFS exports by approximate name, on every cluster.

    ./find-share.py genesys_dev
    ./find-share.py "dev genesis"        # typos and word order do not matter
    ./find-share.py                      # asks for the name

The best matches come first. Upper and lower case and punctuation are ignored.
Use --min-score to get fewer or more matches, and --csv for a spreadsheet.

Covers every profile saved with "hnasctl config set", or just HNAS_PROFILE. The
virtual volume columns are empty for shares that are not inside one. If
something cannot be read, the rest is still shown and the exit code is 1.
Needs nas-inserts.py in the same folder. Uses only the standard library.
"""

import argparse
import csv
import importlib.util
import re
import sys
from concurrent.futures import ThreadPoolExecutor
from difflib import SequenceMatcher
from pathlib import Path
from urllib.parse import quote

HEADERS = ["MATCH", "CLUSTER", "EVS", "STORAGE POOL", "FILESYSTEM", "FS USED", "FS CAPACITY",
           "FS % USED", "FS REPL TARGET", "VVOL", "VVOL USED", "VVOL CAPACITY", "TYPE", "SHARE/EXPORT"]


def load_nas_inserts():
    path = Path(__file__).resolve().with_name("nas-inserts.py")
    if not path.exists():
        sys.exit(f"find-share: {path} is missing")
    sys.dont_write_bytecode = True
    spec = importlib.util.spec_from_file_location("nas_inserts", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


nas = load_nas_inserts()
first = nas.first


# --- Matching ---


def ratio(a, b):
    return SequenceMatcher(None, a, b, autojunk=False).ratio()


def match_score(query, name):
    """Return how well name matches query, from 0 to 100."""
    query, name = query.casefold().strip(), name.casefold().strip()
    if query == name:
        return 100
    query_words, name_words = re.findall(r"[^\W_]+", query), re.findall(r"[^\W_]+", name)
    if not query_words or not name_words:
        return 90 if query and query in name else 0
    q, n = "".join(query_words), "".join(name_words)
    if q == n:
        return 99
    if q in n:
        return round(85 + 13 * len(q) / len(n))
    # The whole name, then each word on its own, then a misspelled part of a longer name.
    scores = [ratio(q, n)]
    scores.append(0.95 * sum(max(ratio(w, x) for x in name_words) * len(w)
                             for w in query_words) / len(q))
    if 4 <= len(q) < len(n):
        scores.append(0.9 * max(ratio(q, n[i:i + len(q)]) for i in range(len(n) - len(q) + 1)))
    return min(round(100 * max(scores)), 97)


# --- Reading ---


def human_bytes(n):
    """Format a byte count the way hnasctl does, e.g. 1.50 TiB."""
    if n is None:
        return ""
    if n < 1024:
        return f"{n} B"
    value = float(n)
    for unit in ("B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"):
        if value < 1024 or unit == "EiB":
            break
        value /= 1024
    return f"{value:.1f} {unit}" if value >= 100 else f"{value:.2f} {unit}"


def id_path(path, item_id):
    return path.format(quote(str(item_id), safe=""))


def search_cluster(profile, query, min_score):
    """Return (rows, problems). Each row starts with its score."""
    problems = []

    def get(what, paths):
        """GET every path; yield (index, result) for those that worked."""
        for i, result in enumerate(nas.get_all(profile, paths)):
            if result["ok"]:
                yield i, result
            else:
                problems.append(f"cannot read {what[i]}: {result.get('error')}")

    try:
        base = ["virtual-servers", "filesystems", "storage-pools"]
        results = nas.get_all(profile, [f"/storage/{p}" for p in base])
        if not results[2]["ok"] and nas.not_found(results[2]):
            results[2] = nas.get_all(profile, ["/storage/spans"])[0]
        for name, result in zip(base, results):
            if not result["ok"]:
                raise nas.ClusterError(f"cannot read {name}: {result.get('error')}")
        evss, filesystems, pools = map(nas.items_of, results)
        # EVS 0 is for administration and has no shares.
        evss = [e for e in evss if nas.number(first(e, "virtualServerId", "evsId")) != 0]
        fs_index = nas.index_by(filesystems, "objectId", "filesystemId", "id")
        pool_index = nas.index_by(pools, "storagePoolId", "spanId", "objectId", "id")

        # Shares and exports of every EVS; keep the ones that match.
        what, paths, sources = [], [], []
        for evs in evss:
            evs_id = first(evs, "virtualServerId", "evsId", "objectId", "id")
            evs_name = first(evs, "name", "label") or f"EVS {evs_id}"
            for kind, end in (("SMB", "cifs"), ("NFS", "nfs")):
                what.append(f"{kind} shares of EVS {evs_name}")
                paths.append(id_path("/storage/virtual-servers/{}/" + end, evs_id))
                sources.append((kind, evs_name))
        matches = []
        for i, result in get(what, paths):
            for share in nas.items_of(result):
                name = str(first(share, "name", "shareName", "exportName") or "")
                score = match_score(query, name)
                if score >= min_score:
                    fs = fs_index.get(str(share.get("filesystemId")))
                    matches.append((score, name, *sources[i], share, fs))

        # Virtual volumes, only of the filesystems that matter.
        needed = list({id(m[5]): m[5] for m in matches if m[5]}.values())
        vvols = {}
        for i, result in get(
                [f"virtual volumes of filesystem {first(fs, 'label', 'name')}" for fs in needed],
                [id_path("/storage/filesystems/{}/virtual-volumes",
                         first(fs, "objectId", "filesystemId", "id")) for fs in needed]):
            vvols[id(needed[i])] = [
                (nas.normal_path(path), None, vvol) for vvol in nas.items_of(result)
                if (path := first(vvol, "filesystemPath", "path"))]
        inside = []
        for *_, share, fs in matches:
            path = first(share, "filesystemPath", "path", "exportPath")
            inside.append(nas.vvol_for(path, vvols.get(id(fs), [])) if path else None)

        # Their sizes, where the list did not give them.
        unsized = list({id(v): v for v in inside
                        if v and v.get("totalVolumeCapacity") is None}.values())
        for i, result in get(
                [f"size of virtual volume {first(v, 'name', 'virtualVolumeName')}" for v in unsized],
                [id_path("/storage/virtual-volumes/{}",
                         first(v, "objectId", "virtualVolumeId", "id")) for v in unsized]):
            body = result.get("body")
            if isinstance(body, dict):
                inner = body.get("virtualVolume")
                unsized[i].update(inner if isinstance(inner, dict) else body)
    except (nas.ClusterError, ValueError) as err:
        return [], [f"cluster not searched: {err}"]

    rows = []
    for (score, name, kind, evs_name, share, fs), vvol in zip(matches, inside):
        fs, vvol = fs or {}, vvol or {}
        used = nas.used_bytes(fs)
        capacity = nas.number(first(fs, "totalCapacity", "capacity"))
        target = fs.get("isObjectReplicationTarget")
        pool_id = first(fs, "storagePoolId", "spanId")
        pool = pool_index.get(str(pool_id), {})
        rows.append([
            score, profile or "default", evs_name,
            first(pool, "label", "name") or first(fs, "spanLabel") or pool_id or "",
            first(fs, "label", "name") or first(share, "filesystemLabel", "filesystemId") or "",
            human_bytes(used),
            human_bytes(capacity),
            f"{used * 100 / capacity:.1f}%" if capacity and used is not None else "",
            "" if target is None else "yes" if target is True else "no",
            first(vvol, "name", "virtualVolumeName") or "",
            human_bytes(nas.number(vvol.get("usageVolumeCapacity"))),
            human_bytes(nas.number(vvol.get("totalVolumeCapacity"))),
            kind, name,
        ])
    return rows, problems


def print_table(rows):
    rows = [HEADERS] + [[str(cell) or "-" for cell in row] for row in rows]
    widths = [max(map(len, column)) for column in zip(*rows)]
    for row in rows:
        print("  ".join(cell.ljust(width) for cell, width in zip(row, widths)).rstrip())


def main():
    parser = argparse.ArgumentParser(
        description="Find SMB shares and NFS exports by approximate name, on every cluster.")
    parser.add_argument("name", nargs="*", help="the name, or part of it (asked for if left out)")
    parser.add_argument("--min-score", type=int, default=70, metavar="N",
                        help="how close a match must be, from 1 to 100 (default: %(default)s)")
    parser.add_argument("--csv", action="store_true", help="print CSV instead of a table")
    args = parser.parse_args()
    if not 1 <= args.min_score <= 100:
        parser.error("--min-score must be from 1 to 100")

    query = " ".join(args.name).strip()
    if not query and not args.name:
        sys.stderr.write("Share or export name: ")
        sys.stderr.flush()
        query = sys.stdin.readline().strip()
    if not query:
        parser.error("no name given")

    profiles = nas.find_profiles()
    with ThreadPoolExecutor(nas.MAX_PARALLEL_CLUSTERS) as executor:
        results = list(executor.map(lambda p: search_cluster(p, query, args.min_score), profiles))

    rows, failed = [], False
    for profile, (found, problems) in zip(profiles, results):
        rows += found
        for problem in problems:
            failed = True
            nas.log(problem, profile or "default")
    rows.sort(key=lambda r: (-r[0], r[-1].casefold(), r[1], r[2]))
    for row in rows:
        row[0] = f"{row[0]}%"

    sys.stdout.reconfigure(encoding="utf-8", newline="\n")
    if args.csv:
        writer = csv.writer(sys.stdout, lineterminator="\n")
        writer.writerow(HEADERS)
        writer.writerows(rows)
    elif rows:
        print_table(rows)
    if not rows:
        nas.log(f'find-share: nothing matches "{query}"; a lower --min-score finds more')
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
