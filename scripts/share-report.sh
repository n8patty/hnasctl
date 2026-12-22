#!/usr/bin/env bash
set -euo pipefail
d=$(mktemp -d); trap 'rm -rf "$d"' EXIT
hnasctl pools list   -o ndjson > "$d/pools"
hnasctl fs list      -o ndjson > "$d/fs"
hnasctl shares list  -o ndjson > "$d/shares"
hnasctl exports list -o ndjson > "$d/exports"

jq -nr --slurpfile pools "$d/pools" --slurpfile fs "$d/fs" \
       --slurpfile shares "$d/shares" --slurpfile exports "$d/exports" '
  def index(f): reduce .[] as $x ({}; reduce ($x | f | values | tostring) as $k (.; .[$k] //= $x));
  ($pools | index(.storagePoolId, .spanId, .objectId, .id)) as $P
  | ($fs  | index(.objectId, .filesystemId, .id)) as $F
  | def row($type):
      . as $s
      | ($F[$s.filesystemId | tostring] // {}) as $f
      | (($f.storagePoolId // $f.spanId) | tostring) as $pid
      | ($P[$pid] // {}) as $p
      | [ $type,
          ($s.name // $s.shareName // $s.exportName),
          ($s.virtualServerId // $s.evsId),
          ($s.path // $s.filesystemPath // $s.exportPath),
          ($f.label // $f.name // $s.filesystemLabel // $s.filesystemId // "unknown"),
          ($p.label // $p.name // $f.spanLabel // $f.storagePoolId // $f.spanId // "unknown") ];
  ["TYPE","NAME","EVS","PATH","FILESYSTEM","STORAGE POOL"],
  ($shares[] | row("SMB")), ($exports[] | row("NFS"))
  | @csv'
