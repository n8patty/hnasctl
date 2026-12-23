# hnasctl — High-Performance Hitachi NAS (HNAS) REST API CLI

`hnasctl` is a zero-dependency Go 1.22 CLI for managing Hitachi NAS Platform (HNAS) / VSP One File clusters over the HNAS File Storage REST API (`v7`, `v8`, `v9`) using API key authentication (`X-Api-Key`).

## Highlights

- **Zero external dependencies**: Compiles offline with Go 1.22+ standard library only (`go.mod` has no `require` entries), producing a compact static binary (`CGO_ENABLED=0`).
- **High-performance HTTP engine**:
  - Persistent HTTP/2 + keep-alive connection pooling (`MaxIdleConns=128`, `MaxIdleConnsPerHost=64`)
  - LRU TLS session cache (`tls.NewLRUClientSessionCache`) to minimize TLS handshake overhead on port `8444`
  - Bounded concurrent worker pool for multi-resource `status`, parallel `snapshots bulk-create`, and streaming `batch` execution
  - Automatic retries with capped exponential backoff + jitter and `Retry-After` support on transient errors (`429`, `5xx`, network errors)
  - Optional `httptrace` latency diagnostics (`--timing` / `-v`) with API key redaction (`****1234`)
  - Async HTTP `202 Accepted` job polling (`--wait`)
  - 64 KiB buffered output writers for fast table, wide, JSON, compact JSON, NDJSON, CSV, TSV, and quiet ID rendering
- **Multi-version HNAS resilience**: Supports API versions `v7`, `v8`, `v9` (`--api-version`), uses official HNAS REST routes (`/storage/virtual-servers/{id}/cifs`, `/storage/virtual-servers/{id}/nfs`, `/storage/filesystem-shares/{cifs|nfs}`, `/storage/filesystem-snapshots/{fsId}/null`, `/storage/filesystems/{fsId}/virtual-volumes`, `/storage/virtual-volumes/{objectId}/quotas`), fans out concurrently across EVSs/filesystems when cluster-wide listings are requested, and includes a direct `raw` endpoint escape hatch.
- **Multi-cluster profiles**: Persists named cluster profiles in `~/.config/hnasctl/config.json` with strict `0600` permissions.

## Build & Install (Go 1.22+)

```bash
go install github.com/n8patty/hnasctl/cmd/hnasctl@latest
```

Or build from source:

```bash
go build -trimpath -ldflags "-s -w" -o bin/hnasctl ./cmd/hnasctl
# or:
make build
```

Run tests and benchmarks:

```bash
make test
make bench
```

## Authentication & Configuration

Generate an API key on your HNAS cluster via the HNAS CLI:

```text
hnas:$ apikey-create "hnasctl-admin"
```

Then save a profile (recommended) or use environment variables / CLI flags:

```bash
# Save a named profile (stored at ~/.config/hnasctl/config.json with mode 0600)
./bin/hnasctl config set prod \
  --endpoint 172.27.5.11 \
  --api-key "$HNAS_API_KEY" \
  --api-version v9 \
  --insecure \
  --use

# Verify connectivity and API key auth
./bin/hnasctl config test
```

If no port is specified on `--endpoint`, `hnasctl` automatically normalizes it to `https://<host>:8444`.

### Configuration Precedence

1. CLI flags (`--endpoint`, `--api-key`, `--api-version`, `--auth-header`, `--insecure`, `--ca-cert`, `--timeout`, `--retries`)
2. Environment variables (`HNAS_ENDPOINT`, `HNAS_API_KEY`, `HNAS_API_VERSION`, `HNAS_AUTH_HEADER`, `HNAS_INSECURE`, `HNAS_CA_CERT`, `HNAS_PROFILE`, `HNAS_TIMEOUT`, `HNAS_RETRIES`, `HNAS_CONFIG`)
3. Active profile in `~/.config/hnasctl/config.json`
4. Defaults (`api_version=v9`, `auth_header=X-Api-Key`, `timeout=30s`, `retries=3`)

### Working with Multiple Clusters

Save one profile per HNAS cluster, then choose which one each command runs against:

```bash
# Save a profile for each cluster (add --insecure or --ca-cert for self-signed certificates)
hnasctl config set prod --endpoint 172.27.5.11 --api-key "$PROD_KEY" --use
hnasctl config set dr   --endpoint 172.28.5.11 --api-key "$DR_KEY"

# See all profiles (the active one is marked with *) and check that one connects
hnasctl config list
hnasctl --profile dr config test

# Commands use the active profile unless told otherwise
hnasctl fs list                      # prod
hnasctl --profile dr fs list         # dr, for this command only (short form: -p dr)
hnasctl config use dr                # make dr the active profile

# Choose a profile for a whole shell session or a script
export HNAS_PROFILE=dr
hnasctl status
unset HNAS_PROFILE

# Run the same command on every cluster
for cluster in $(hnasctl config list -o quiet); do
  echo "== $cluster"
  hnasctl --profile "$cluster" pools list
done

# Save one share/export report per cluster (from a clone of this repo)
for cluster in $(hnasctl config list -o quiet); do
  HNAS_PROFILE="$cluster" ./scripts/share-report.py > "shares-$cluster.csv"
done

# Find a share or export by approximate name on every cluster
./scripts/find-share.py genesys_dev
```

`HNAS_ENDPOINT` and `HNAS_API_KEY` override every profile, including one chosen with `--profile`. Unset them when working with multiple clusters; otherwise commands can go to the wrong cluster or use the wrong key.

## Usage Examples

```bash
# Concurrent cluster overview (fetches nodes, EVSs, pools, filesystems, drives in parallel)
hnasctl status
hnasctl status --watch 5s
hnasctl status -o json

# Nodes, EVSs, Storage Pools (Spans), System Drives, Device / Network
hnasctl nodes list -o wide
hnasctl evs list
hnasctl evs enable 2 --wait
hnasctl pools list
hnasctl drives list -o csv
hnasctl device info
hnasctl device interfaces
hnasctl device ntp

# Filesystems (human-readable sizes supported: 500G, 2TiB, etc.)
hnasctl fs list --evs 1 -o wide
hnasctl fs create --label finance --pool 1 --evs 1 --capacity 2TiB --thin --wait
hnasctl fs expand fs-1 --capacity 4TiB --wait
hnasctl fs mount fs-1
hnasctl fs delete fs-1 --yes

# SMB/CIFS Shares & NFS Exports
hnasctl shares list                  # queries all EVSs concurrently via /storage/virtual-servers/{id}/cifs
hnasctl shares list --evs 1
hnasctl shares auth <share-object-id>
hnasctl shares create --name finance --fs <fs-id> --evs 1 --path '\finance' --comment "Finance Dept"
hnasctl exports list                 # queries all EVSs concurrently via /storage/virtual-servers/{id}/nfs
hnasctl exports list --evs 1 -o wide
hnasctl exports create --name /exports/app --fs <fs-id> --evs 1 --path /app --access "10.0.0.0/24(rw)"

# Snapshots (including high-throughput parallel snapshots across all filesystems)
hnasctl snapshots list               # queries all filesystems concurrently via /storage/filesystem-snapshots/{fsId}/null
hnasctl snapshots list --fs <fs-id>
hnasctl snapshots create --fs <fs-id> --name pre-upgrade
hnasctl snapshots bulk-create --name nightly-20261215 --all --concurrency 16

# Object Replication, REST API v9 only (<policy> is a name or ID; filesystems can be given by label or ID)
hnasctl replication policies list -o wide
hnasctl replication policies create --name finance-dr --fs finance --dest-ip 10.20.0.5 --dest-fs finance_dr
hnasctl replication policies update finance-dr --dest-ip 10.20.0.6     # other settings are kept
hnasctl replication policies delete finance-dr --yes
hnasctl replication start finance-dr --type DRY                        # test run; omit --type for a real one
hnasctl replication stop finance-dr
hnasctl replication last-report finance-dr --log
hnasctl replication reports finance-dr                                 # every run
hnasctl replication schedules list
hnasctl replication schedules create-periodic finance-dr --interval 1 --unit DAY --start "2027-01-01 02:00"
hnasctl replication schedules create-once finance-dr --at "2027-01-01 02:00"
hnasctl replication schedules update <schedule-object-id> --disable
hnasctl replication port                                               # port this cluster listens on
hnasctl replication delete-reports finance-dr --yes
hnasctl replication target snapshots finance_dr                        # replicated snapshots, on the destination cluster
hnasctl replication target enable finance_dr --yes                     # on the destination cluster

# Virtual Volumes & Quotas
hnasctl vvols list --fs <fs-id>
hnasctl vvols get <vvol-object-id>   # includes total/usage volume capacity and file count
hnasctl quotas list --vvol <vvol-object-id>
hnasctl quotas create --vvol <vvol-object-id> --limit 500GiB --warning-pct 80 --severe-pct 90

# Direct REST escape hatch (works with any endpoint/version)
hnasctl raw GET /storage/nodes --timing
hnasctl raw GET /storage/file-devices/ntp-servers -o json-compact
hnasctl raw POST /storage/snapshots -d '{"filesystemId":"fs-1","name":"manual"}' --wait

# High-throughput parallel batch engine (NDJSON or 'METHOD /path [json]' lines)
printf "GET /storage/nodes\nGET /storage/virtual-servers\nGET /storage/storage-pools\n" \
  | hnasctl batch --concurrency 8 -o ndjson

# Shell completion
source <(hnasctl completion bash)
```

## Output Formats (`-o` / `--output`)

- `table` (default): aligned human-readable columns
- `wide`: extended columns
- `json`: pretty-printed lossless JSON
- `json-compact`: single-line minified JSON
- `ndjson`: newline-delimited JSON (ideal for `jq` streaming)
- `csv` / `tsv`: spreadsheet/script-friendly delimited output
- `quiet`: resource IDs only (ideal for `xargs` pipelines)

## Exit Codes

| Code | Meaning |
| --- | --- |
| `0` | Success |
| `1` | General runtime or API error |
| `2` | Invalid CLI arguments or flags |
| `3` | Authentication / authorization error (`401` / `403`) |
| `4` | Resource not found (`404`) |
| `130` | Interrupted (`SIGINT` / `SIGTERM`) |

## License

MIT License — see [LICENSE](LICENSE).
