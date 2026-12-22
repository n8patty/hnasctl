#!/usr/bin/env node
// Prints a CSV of every SMB share and NFS export with its filesystem and
// storage pool. Node.js equivalent of share-report.sh; needs no npm packages.
'use strict';

const { spawnSync } = require('node:child_process');

// Runs "hnasctl <resource> list"; its warnings and errors go straight to stderr.
function list(resource) {
  const res = spawnSync('hnasctl', [resource, 'list', '-o', 'ndjson'], {
    encoding: 'utf8',
    maxBuffer: Infinity,
    stdio: ['ignore', 'pipe', 'inherit'],
  });
  if (res.error) {
    console.error(`share-report: cannot run hnasctl: ${res.error.message}`);
    process.exit(1);
  }
  if (res.status !== 0) process.exit(res.status ?? 1);
  return res.stdout.split('\n').filter((line) => line.trim()).map((line) => JSON.parse(line));
}

// Maps every ID an item is known by to that item; the first item wins.
function indexBy(items, keys) {
  const index = new Map();
  for (const item of items) {
    for (const key of keys) {
      const id = item[key];
      if (id != null && !index.has(String(id))) index.set(String(id), item);
    }
  }
  return index;
}

function csvField(value) {
  if (value == null) return '';
  return typeof value === 'string' ? `"${value.replaceAll('"', '""')}"` : String(value);
}

const pools = indexBy(list('pools'), ['storagePoolId', 'spanId', 'objectId', 'id']);
const filesystems = indexBy(list('fs'), ['objectId', 'filesystemId', 'id']);
const shares = list('shares');
const exportsList = list('exports');

function row(type, s) {
  const fs = filesystems.get(String(s.filesystemId)) ?? {};
  const poolId = fs.storagePoolId ?? fs.spanId;
  const pool = pools.get(String(poolId)) ?? {};
  return [
    type,
    s.name ?? s.shareName ?? s.exportName,
    s.virtualServerId ?? s.evsId,
    s.path ?? s.filesystemPath ?? s.exportPath,
    fs.label ?? fs.name ?? s.filesystemLabel ?? s.filesystemId ?? 'unknown',
    pool.label ?? pool.name ?? fs.spanLabel ?? poolId ?? 'unknown',
  ];
}

const rows = [
  ['TYPE', 'NAME', 'EVS', 'PATH', 'FILESYSTEM', 'STORAGE POOL'],
  ...shares.map((s) => row('SMB', s)),
  ...exportsList.map((e) => row('NFS', e)),
];
process.stdout.write(rows.map((r) => r.map(csvField).join(',') + '\n').join(''));
