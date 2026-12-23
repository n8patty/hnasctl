#!/usr/bin/env python3
"""Generate UPDATE statements that set the contact emails of each virtual volume.

The emails come from HNAS through hnasctl, for every saved profile or just
HNAS_PROFILE. Several emails are joined with commas. The statements update the
nas_vvol rows that nas-inserts.py wrote, so load those first.

The schema has no column for emails. The first time, add it with --add-column:

    ./vvol-emails.py --add-column > emails.sql
    sandb -db nas.sdb -f emails.sql

After that, leave --add-column out. If the table already has a column for them
under another name than contact_emails, give it with --column.

If you use a settings file with nas-inserts.py, pass it here too, because it can
change the cluster names. Virtual volumes without emails are not updated.
Needs nas-inserts.py in the same folder. Uses only the standard library.
"""

import argparse
import importlib.util
import json
import re
import sys
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from urllib.parse import quote


def load_nas_inserts():
    path = Path(__file__).resolve().with_name("nas-inserts.py")
    if not path.exists():
        sys.exit(f"vvol-emails: {path} is missing")
    sys.dont_write_bytecode = True
    spec = importlib.util.spec_from_file_location("nas_inserts", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


nas = load_nas_inserts()


def join_emails(vvol):
    emails = vvol.get("emails") or []
    if isinstance(emails, str):
        emails = [emails]
    emails = [str(e).strip() for e in emails if e]
    return ",".join(dict.fromkeys(e for e in emails if e))


def get_details(profile, vvols):
    """Return the vvols, reading those that the list gave without emails one by one."""
    missing = [i for i, v in enumerate(vvols) if "emails" not in v]
    ids = [nas.first(vvols[i], "objectId", "virtualVolumeId", "id") for i in missing]
    results = nas.get_all(profile, [
        f"/storage/virtual-volumes/{quote(str(vvol_id), safe='')}" for vvol_id in ids])
    vvols, errors = list(vvols), {}
    for i, result in zip(missing, results):
        body = result.get("body")
        if not result["ok"] or not isinstance(body, dict):
            errors[i] = result.get("error") or "unexpected response"
            continue
        inner = body.get("virtualVolume")
        vvols[i] = {**vvols[i], **(inner if isinstance(inner, dict) else body)}
    return vvols, errors


def read_cluster(profile, settings, column):
    """Return (statements, problems, number of vvols without emails)."""
    cluster = nas.Converter(profile, settings, False)
    try:
        cluster.read()
        cluster_id = nas.lookup("cluster_id", "nas_cluster", cluster_name=cluster.cluster_name())

        filesystems = {}
        for fs in cluster.filesystems:
            name = nas.first(fs, "label", "name")
            if name in filesystems or not name:
                cluster.leave_out(f"virtual volumes of filesystem {name}",
                                  "its name is missing or used twice")
                continue
            filesystems[name] = nas.first(fs, "objectId", "filesystemId", "id")
        parents = [(f"filesystem {name}", fs_id) for name, fs_id in filesystems.items()]

        found, seen = [], set()
        for i, vvols in cluster.read_children("virtual volumes", parents,
                                              "/storage/filesystems/{}/virtual-volumes"):
            fs_name = list(filesystems)[i]
            for vvol in vvols:
                name = nas.first(vvol, "name", "virtualVolumeName")
                if not name or (fs_name, name) in seen:
                    cluster.leave_out(f"virtual volume {name} in {fs_name}",
                                      "its name is missing or used twice")
                    continue
                seen.add((fs_name, name))
                found.append((fs_name, name, vvol))

        details, errors = get_details(profile, [vvol for _, _, vvol in found])
    except (nas.ClusterError, ValueError) as err:
        return [], [f"cluster left out: {err}"], 0

    statements, without = [], 0
    for i, ((fs_name, name, _), vvol) in enumerate(zip(found, details)):
        if i in errors:
            cluster.leave_out(f"virtual volume {name} in {fs_name}", errors[i])
            continue
        emails = join_emails(vvol)
        if not emails:
            without += 1
            continue
        fs_id = nas.lookup("fs_id", "nas_filesystem", cluster_id=cluster_id, fs_name=fs_name)
        statements.append(f"UPDATE nas_vvol SET {column} = {nas.literal(emails)}\n"
                          f"WHERE vvol_name = {nas.literal(name)} AND fs_id = {fs_id};")
    return statements, [f"left out {p}" for p in cluster.left_out], without


def main():
    parser = argparse.ArgumentParser(
        description="Generate UPDATE statements for the contact emails in sandb's nas_vvol table.",
        epilog="See the top of this file for details.")
    parser.add_argument("--add-column", action="store_true",
                        help="also add the column; use this the first time only")
    parser.add_argument("--column", default="contact_emails",
                        help="nas_vvol column for the emails (default: %(default)s)")
    parser.add_argument("--settings", metavar="FILE",
                        help="the settings file used with nas-inserts.py, if any")
    args = parser.parse_args()
    if not re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", args.column):
        parser.error("--column must be a plain column name")

    settings = {}
    if args.settings:
        try:
            with open(args.settings, encoding="utf-8") as f:
                settings = json.load(f)
        except (OSError, ValueError) as err:
            sys.exit(f"vvol-emails: cannot read settings: {err}")
        if not isinstance(settings, dict):
            sys.exit("vvol-emails: the settings file must hold a JSON object")

    profiles = nas.find_profiles()
    with ThreadPoolExecutor(nas.MAX_PARALLEL_CLUSTERS) as executor:
        results = list(executor.map(
            lambda p: read_cluster(p, settings.get(p or "default") or {}, args.column), profiles))

    out = ["-- Generated by hnasctl/scripts/vvol-emails.py"]
    if args.add_column:
        out.append(f"ALTER TABLE nas_vvol ADD COLUMN {args.column} TEXT;")
    out.append("BEGIN TRANSACTION;")
    all_problems = []
    for profile, (statements, problems, without) in zip(profiles, results):
        label = profile or "default"
        out.append(f"\n-- {label}: {len(statements)} virtual volumes with emails")
        out += statements
        for problem in problems:
            nas.log(problem, label)
            all_problems.append(f"[{label}] {problem}")
        nas.log(f"{len(statements)} virtual volumes with emails, {without} without", label)
    out.append("\nCOMMIT;")
    if all_problems:
        out.append("\n-- Left out:")
        out += ["-- " + " ".join(p.split()) for p in all_problems]

    sys.stdout.reconfigure(encoding="utf-8", newline="\n")
    print("\n".join(out))
    sys.exit(1 if all_problems else 0)


if __name__ == "__main__":
    main()
