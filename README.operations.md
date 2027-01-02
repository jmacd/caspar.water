# Caspar Water Operations

## Pond Configs

Four canonical configs in `config/`, one per pond type:

| File | Pond | What it does |
|------|------|-------------|
| `config/water.yaml` | Water | Dirs, logfile-ingest, backup, temporal-reduce, analysis |
| `config/noyo.yaml` | Noyo | Dirs, git-ingest (noyo site templates + laketech data), backup, hydrovu, column-rename, combine/single/reduce, sitegen |
| `config/septic.yaml` | Septic | Dirs, logfile-ingest, backup, temporal-reduce |
| `config/site.yaml` | Site | Dirs, git-ingest (content, templates, images), cross-pond imports (water/noyo/septic), sitegen |

Each uses `${env:VAR}` for deployment-specific values (S3 credentials, data paths, git ref).

## Site Content

Site content (markdown pages, templates, images) lives in the git repo and is
pulled into ponds via the `git-ingest` factory.  Each git-ingest mknod is a
dynamic directory — content is served directly from git objects after a
`pond run <path> pull` fetches the repo.  No host-copy or file-push needed.

| Repo path | Used by | Pond mknod path | git-ingest prefix |
|-----------|---------|-----------------|-------------------|
| `site/content/` | Site pond | `/content` | `site/content` |
| `site/templates/` | Site pond | `/templates` | `site/templates` |
| `site/img/` | Site pond | `/img` | `site/img` |
| `config/noyo/site/` | Noyo pond | `/system/site` | `config/noyo/site` |

Laketech archive data (HydroVu HTML exports) is pulled from a separate repo:

| Repo | Pond mknod path | git-ingest prefix |
|------|-----------------|-------------------|
| `jmacd/noyo-blue-econ` | `/laketech/data` | `laketech` |

Each mknod has its own bare repo cache (`{pond}/git/{node-id}.git`), so each
must be pulled individually.  The `prefix` field filters the repo tree so
only the relevant subtree is served.  Staging ponds track the configured
`GIT_REF` branch; production ponds always track `main`.

The noyo pond's sitegen config at `/system/etc/90-sitegen` is used by the
site pond's `subsites:` directive — the site pond imports the full noyo tree
and builds the Noyo Harbor subsite from it.

## Shared Scripts

| File | Purpose |
|------|---------|
| `config/scripts/pond.sh` | Podman wrapper — runs `pond` in a container with the right volumes, env, and image |
| `config/scripts/run.sh` | Systemd timer entrypoint — dispatches by pond type (git-pull/ingest/collect/pull/sitegen). When a site step fails, it republishes the last successful pages with current pond statuses and a "Site build" alarm, runs maintenance, and exits 1 |
| `config/scripts/reset.sh` | Erases a staging S3 bucket for an instance — reads credentials from an env file |
| `config/systemd/pond@.service` | Systemd template unit — runs `run.sh %i` for each instance |

## Environment Variables

Used by `${env:VAR}` in configs. Set in env files (terraform-generated) or `local/env.sh`.

| Variable | Used by | Example |
|----------|---------|---------|
| `S3_ENDPOINT` | All backup/import | `http://watershop.casparwater.us:9000` |
| `S3_REGION` | All backup/import | `us-east-1` |
| `S3_ACCESS_KEY` | All backup/import | MinIO or R2 key |
| `S3_SECRET_KEY` | All backup/import | MinIO or R2 secret |
| `S3_ALLOW_HTTP` | All backup/import | `true` for MinIO |
| `S3_URL` | Backup push URL | `s3://water-staging` |
| `GIT_REF` | Git-ingest ref | `main` or branch name |
| `SITE_BASE_URL` | Sitegen base URL | `/` or `/noyo-harbor/` |
| `DATA_DIR` | Water/septic ingest | Host path to NFS data, mounted at `/data` |
| `HYDRO_KEY_ID` | HydroVu API | OAuth client ID |
| `HYDRO_KEY_VALUE` | HydroVu API | OAuth client secret |
| `WATER_S3_URL` | Site imports | `s3://water-staging` |
| `NOYO_S3_URL` | Site imports | `s3://noyo-staging` |
| `SEPTIC_S3_URL` | Site imports | `s3://septic-staging` |
| `AZURE_STORAGE_ACCOUNT` | Production storage | Azure storage account name |
| `AZURE_TENANT_ID` | Production storage | Service-principal tenant |
| `AZURE_CLIENT_ID` | Production storage | Per-instance writer or reader identity |
| `AZURE_CLIENT_SECRET` | Production storage | Per-instance credential |
| `AZURE_URL` | Production producer backup | `az://water-prod-0003` |
| `WATER_AZURE_URL` | Production site import | `az://water-prod-0003` |
| `NOYO_AZURE_URL` | Production site import | `az://noyo-prod-0003` |
| `SEPTIC_AZURE_URL` | Production site import | `az://septic-prod-0003` |

## Local Development

Pull requests to `main` run two general GitHub Actions checks. **Go and Wat tests**
runs the root Go module with hledger installed, plus the synthetic statement
parser tests. **Watertown deployment tests** pulls `latest-amd64` from GHCR,
records its digest, and uses that image's `pond` binary and vendor assets for
the water-config, self-monitoring, beacon, and Sitegen checks. Browser tests
use the pinned Watertown browser suite. The monitoring check loads the
Caspar pages rendered by the latest image with synthetic sensor and run reports.

`POND_BIN=/path/to/pond python3 config/scripts/check-site-inputs.py` checks
the pond resource files without attaching remotes and runs Sitegen on the
checkout's Markdown, including templates normally expanded only by live data.
It needs PyYAML, but no production credentials or archives. The render checks
parsing and page generation; it does not validate production measurements.

```bash
cd local
./setup.sh          # pond init + pond apply -f config/site.yaml
./sync.sh           # pull content from git + data from staging MinIO
./generate.sh       # run sitegen
./serve.sh          # serve locally
./refresh.sh        # quick content iteration (git pull + rebuild)
```

Env vars come from `local/env.sh` (MinIO on watershop, staging buckets, GIT_REF from current branch).
Note: `refresh.sh` only sees committed changes (git-ingest reads from the repo).

Validate the exact checked-in water configuration against the current
Watertown checkout with a disposable, empty pond:

```bash
make test-water-config
```

This applies `config/water.yaml` twice, checks its typed public schemas,
validates the empty-input monitor report, and runs a quick filesystem check.
Set `KEEP_WATER_SMOKE=1` to retain the temporary pond for inspection.

## Collector inventory

Use `caspar.water4` for staging and production. Run `go install ./cmd/deploy`
from the repository root. Inspection is read-only.

```sh
deploy                     # three collectors, then Watershop staging and production
deploy status              # compact fleet table including Selfmon and cloud
deploy status pumphouse    # service uptime and next promotion
deploy status gateway      # the receiver on Watershop (also accepts watershop)
deploy status staging      # per-job builds, last success and next run (UTC)
deploy status production   # selected image and the build each job used
deploy status selfmon      # native package and Selfmon timer on Watershop
deploy status cloud        # native production jobs via Watershop's cloud SSH alias
deploy status --config     # compare host YAML with Git and local Terraform state
deploy status --config staging  # restrict the comparison to one instance
deploy status --config -v staging  # include the scripts, service and timers
deploy status --config -v --ref origin/main  # compare with local origin/main
deploy plan watertown staging --ref HEAD    # preview differences and shared files
deploy plan collector gateway               # preview the receiver's files
deploy status -v staging   # full diagnostics for one instance
deploy status --verbose    # full diagnostics for all instances
deploy doctor              # local Terraform state and Linode read access
deploy --local             # desired versions only, from any Caspar checkout
deploy doctor --local      # local prerequisites, without API calls
```

**Target** is the selected version or channel. **On disk** shows what is
installed or cached; **Observed** shows what ran. Terminal tables use green
for healthy results, cyan for running jobs, yellow for pending changes,
blocked promotions or mixed builds, and red for failures.
Set `NO_COLOR=1` for plain text. Piped and redirected output is plain.

`deploy` uses existing SSH access to `root@pumphouse`, `root@septicplaystation`
and `watershop`. The full `status` report also uses Watershop's existing
SSH route to `cloud` with strict host key checking. **Arch** is the host's
Debian architecture. For collectors, **Observed** comes from the executable
of `collector.service`'s main process. **On disk** is the Debian package
from `dpkg-query`. Installing a package leaves a standalone collector
running until its unit switches to the packaged executable. Standalone
binaries report their distribution version but lack a packaged source record.
The service start time records process uptime, not the last sensor delivery.

For collectors, **Target** (**Selected** in the full report) comes from
[terraform/collectors.yaml](terraform/collectors.yaml).
An empty version leaves the station unpinned. **Latest** is the release
version from the last successful `main` push of the Watermon workflow, read
through `gh` using that commit's manifest. Branch builds do not count. A
station is current when its installed and running package matches its own
selection, even if a newer release exists. The inventory does not install
packages or change Terraform inputs.

For Watertown, **On disk** is a cached image or installed native package.
**Observed** uses the Watertown version labels in Podman start events for
the current or most recent systemd invocation. `mixed` means the builds
differ; `unknown` means evidence is missing. The native package version
alone cannot identify the build used by an earlier job. `status` reports
each job's state, last successful systemd completion and next timer in UTC.
The job result and the health of individual sensor readings are separate.

**Config** means the deployed Caspar Water Git revision. Current installs
do not record it. `status --verbose` shows the full YAML fingerprints and
the evidence for the next promotion. A version in a journal is insufficient
to promote an image by digest.

`deploy status --config` reads the primary YAML files on disk. Add `-v`
to include the main jobs' launch scripts, installed systemd service
templates and timers, plus collector base units and the gateway retry
timer. Shared files appear under each tier that uses them. The comparison
covers these files on disk, not systemd drop-ins, loaded unit state,
environment files or separate maintenance and monitoring jobs.

**Git** compares directly copied files with committed bytes at `HEAD`
by default. `--ref` selects a local revision without fetching or switching
branches. **TF state** uses the checksums recorded by the corresponding
local Terraform root for generated files and station inputs. These remain
the same when selecting another Git revision; no templates are re-rendered.
`-` means that reference does not apply. The table shows eight characters
of each SHA-256; `match` requires equality of the full hashes. Differences
and unavailable required evidence return a nonzero exit status. A match
describes the file today, not which commit deployed it or which settings
a running process loaded.

### Read-only configuration preview

`deploy plan <service> <instance> [--ref revision]` uses the same file
checks as `deploy status --config -v`, showing only differences and missing
evidence. It defaults to `HEAD`. Use `collector` with `septicstation`,
`pumphouse` or `gateway`, and `watertown` with `staging`, `production`,
`selfmon` or `cloud`.

For Watertown on Watershop, the preview reads all three local roles.
The shared upload can change a file used by both staging and production
(`shared change`) or only by other roles (`outside target`). Cloud and
collector previews stay on the named target. A Git difference is an
expected preview result. Missing evidence, conflicting observations of
one file or drift from the local Terraform checksums return a nonzero
status.

Generated files are compared with existing state only. This preview does
not evaluate Terraform, predict template changes, authorize an apply or
change a build. Review a separate Terraform plan before any rollout.

### Deployment prerequisites

`deploy doctor` checks for expected resource addresses in the local state
files. In particular, Watershop needs both the collector and pond records
for a full apply. Missing or partial state calls for locating the authoritative
copy before proceeding. The live check uses the exported `TF_VAR_li_token`
to read Linodes and Domains. It never sources shell profiles. Review a
Terraform plan separately to check the target, variables and changes.
Failed checks return a nonzero exit status and leave other results visible.

### Collector promotion

Choose a published **Watermon Debian version** for Septic Station. `deploy`
uses ORAS (`go install oras.land/oras/cmd/oras@v1.3.2`) on the operator's
machine to read GHCR. The receiver named
`gateway` is on Watershop and needs noninteractive `sudo` there. The former
gateway host stays offline.

```sh
deploy install collector septicstation 0.167.0-4    # example: first published release
deploy promote collector septicstation              # Septic Station -> Pumphouse
deploy promote collector pumphouse                  # Pumphouse -> gateway
```

Each command installs and restarts one collector. Check `deploy status` and
the destination's readings before advancing. In particular, verify device
access after the first native arm64 install on Septic Station. Promotion
uses the **running package**, even when a newer build is available. It
matches the Caspar and Sparkplug revisions against the release manifest
and fetches the destination's architecture. A conflicting destination pin
in `terraform/collectors.yaml` stops the operation. The tool leaves that
file alone.

The installer verifies the transfer checksum and package metadata before
installing. A systemd drop-in switches `collector.service` to
`/usr/bin/watermon` with the existing configuration. Terraform still owns
the base unit and standalone fallback. The installer retains the active
package under `/var/lib/caspar-watermon` for recovery. It checks that the
process stays up and, on Watershop, owns both receiver ports. On activation
failure it attempts to restore the previous package or standalone service
and exits nonzero. Inspect `deploy status <instance>` and the service
journal after a failed or interrupted rollout.

### Watershop image promotion

`deploy promote watertown staging` pins Watershop production to the build
used on staging. The argument names the source. The command checks that all
staging jobs have completed successfully on one digest, pulls that digest,
and atomically writes `~/watertown/state/watertown-production.digest` on
Watershop. Each production timer picks it up on its next run. A run already
in progress finishes with the digest it started with. GitHub tags, the
native Selfmon package and cloud jobs keep their own release schedules.

Deploy the updated `pond.sh` and `run.sh` together through a reviewed
Watershop configuration rollout before the first promotion. Every Watershop
apply uploads the shared scripts. Staging tracks `latest-arm64` and production
continues using `prod-arm64` until its first local pin. Keep the pin outside
the configuration upload and preserve it when restoring the host.

Watershop staging and production jobs use short-lived containers. The
updated wrappers record the exact digest and outcome in `state/<instance>.image`.
`deploy status --verbose` lists full digests where available. During a rollout,
wait for staging to converge. Older installations can show observed versions
from the journal but lack these promotion records. Check production after
its timers have run.

## Watermon Debian packages

[Watermon packages](.github/workflows/watermon.yml) builds the pinned
Collector distribution and Sparkplug receiver on collector-related pushes
and pull requests. Each build produces `armhf` (ARMv7), `arm64` and `amd64`
packages. CI installs and removes each package in a Debian container. On
amd64 it also interrupts two senders with queued data, then checks that the
Watershop receiver writes each reading to the correct temporary archive.

Only pushes to `main` publish to GHCR, after all three builds pass. The
Debian version is the distribution version in `collector/build.yaml` plus
the workflow run number, for example `0.167.0-42`. The same version appears
in `watermon --version`. OpenTelemetry upgrades remain manual. The package
owns `/usr/bin/watermon`; station configuration, queues, credentials, units
and service activation stay with the operator. The Terraform commands below
still provision the standalone binaries. After adoption the systemd drop-in
takes precedence over the base unit's executable.

The publish job summary gives one OCI manifest digest for the whole release.
To retrieve only one architecture with ORAS, set `digest` to the full
`sha256:...` value from that summary and `arch` to the target's
`dpkg --print-architecture`. Run in an empty directory:

```bash
set -euo pipefail
repo=ghcr.io/jmacd/caspar.water/watermon-deb
oras manifest fetch "$repo@$digest" > manifest.json
version=$(jq -er '.annotations["org.opencontainers.image.version"]' manifest.json)
name="watermon_${version}_${arch}"
for file in "$name.deb" "$name.json"; do
  blob=$(jq -er --arg file "$file" \
    '.layers[] | select(.annotations["org.opencontainers.image.title"] == $file) | .digest' manifest.json)
  oras blob fetch --output "$file" "$repo@$blob"
  echo "${blob#sha256:}  $file" | sha256sum -c -
done
test "$(dpkg-deb -f "$name.deb" Architecture)" = "$arch"
test "$(dpkg-deb -f "$name.deb" Version)" = "$version"
jq '{source, sparkplug, version, architecture, sha256}' "$name.json"
```

The JSON also contains `go version -m` build information. Install with
`sudo dpkg -i "$name.deb"` on a disposable Debian host of the matching
architecture. To rehearse rollback, repeat with the previous release digest.
Septic Station currently runs a 32-bit binary on arm64 Debian; verify device
access separately before switching it to native arm64.

## Collector queues and acknowledgments

The NFS JSON archive is the record we want to keep. InfluxDB is a secondary
destination. For a successful Arrow request, pumphouse releases its copy after
the Watershop collector's NFS append returns **and** the InfluxDB exporter has
accepted the batch into its queue. This acknowledges a successful file write,
not a separate NFS `fsync` or backup. The InfluxDB HTTP write can finish later.

| Stage | Buffer | When the caller gets success |
|---|---|---|
| [Pumphouse Arrow exporter](terraform/station/pumphouse/config.yaml) | Local disk, 100,000 metric points, 128 MiB per queue database | The sensor or scraper can continue after durable enqueue. One sender forwards the batch over the radio and waits for Watershop's acknowledgment. |
| [Watershop metrics `queue_batch`](terraform/station/watershop/collector.yaml.tftpl) | RAM, 100,000 metric points, one consumer | `wait_for_result: true` waits for both downstream exporters to return. `block_on_overflow: true` makes a full queue apply backpressure. |
| [InfluxDB exporter](storage/influxdbexporter/factory.go) | RAM, 1,000 **requests** by default | `wait_for_result: false` returns on enqueue; `block_on_overflow: true` waits for space if full. The exporter handles HTTP retries itself. |

**Collect before the radio link.** Previously, gateway-side edgemon scrapes
paused for five to seven minutes when NFS stalled. A queue cannot replay a
scrape that never happened. Pumphouse now scrapes `127.0.0.1:8888` every 30
seconds and sends those points through the same disk queue as Sparkplug and pH.
The `pumphouse` job and original `instance` label preserve series identity.
Prometheus `up` now measures the local scrape; edgemon's ping latency and loss
measure the link to Watershop.

**Size the pumphouse queue for outages.** The previous five-minute retry budget
expired during an otherwise recoverable stall. `timeout: 10m` gives **one
attempt** time to finish; `retry_on_failure.max_elapsed_time: 0s` lets transient
failures retry indefinitely with backoff. One consumer on one Arrow stream is
enough at this rate and limits the number of unacknowledged exports. The
exporter's one-second batch flush sends sparse readings without waiting for a
full batch.

We measured about 660 sensor points and 960 edgemon scrape points per hour:
`100,000 / 1,620` is about **62 hours** at that rate. The 128 MiB cap can bind
first. A full logical queue waits for space; a failed disk enqueue never
reaches the retry loop. `fsync: true` trades extra flash writes for power-loss protection.
Rebound compaction checks once a minute: after allocation reaches 64 MiB, it
reclaims space when live data falls to 8 MiB or less. Its scratch directory is
on the same filesystem, with stale temporary files cleaned up at startup.
Budget room for both files: with about 959 MiB free at rollout, even allowing
128 MiB each for the database and scratch left about 703 MiB of headroom.

**Keep the acknowledgment behind the archive write.** The custom `jsonfile`
exporter appends synchronously. Watershop therefore puts the in-memory
[`queue_batch` processor](collector/build.yaml) *before* the metrics fan-out;
the logs pipeline is unchanged. The processor's 200 ms batch flush controls
how long it collects a batch, not how long NFS may take to write it. The
Watershop collector can buffer in RAM: during a stall, pumphouse still owns
the unacknowledged batch and accumulates the backlog on disk. Watershop capacity
is a burst limit, not another 62 hours of durable retention. InfluxDB retries
transient HTTP failures with jittered exponential backoff and no time limit.
A sustained outage can cause backpressure once its queue fills; a later HTTP
failure alone does not replay an NFS append. InfluxDB points accepted only
into RAM can be lost on collector restart.

**Read the archive by series and timestamp when diagnosing loss.** If the
append succeeds but the acknowledgment times out or is lost, a retry can append
the same points again. During the original stalls, pumphouse reported 17 points
dropped after retry expiry, yet the four pump signals had no missing 30-second
timestamps and each had 59 exact duplicate readings in the archive. Count
missing timestamps and duplicates separately. Queue database size measures
allocated space, not the number of points waiting to be sent.

## Watershop collector and cutover

Watershop (`192.168.80.160`, hostname `watershop`) owns collection while the
former gateway (`192.168.80.40`, hostname `linux`) is away for service. The
Watershop collector uses the same production InfluxDB organization and bucket
and appends to the existing NFS archive:
`/home/shared/water/archive/data/casparwater.json` (metrics) and
`/home/shared/water/archive/data/systemlogs.json` (legacy logs; no active sender).
It also receives Septic Station metrics on a separate Arrow listener
(`192.168.80.160:4319`) and writes `/home/shared/septic/archive/data/septicstation.json`.
The Septic pipeline writes only to its own archive; it does not send to InfluxDB.
It runs as `jmacd`, with no shell wrapper. Terraform installs a native ARM64
collector, a system service, a retry timer, and a root-only environment file.
Keep the existing InfluxDB production write token in Watershop's ignored
`terraform.tfvars` as `collector_influxdb_token`, or set `TF_VAR_collector_influxdb_token`;
do not put it in Git or in a command line.

Build and deploy the receiver **before** changing either sender:

```bash
make -C collector collector.arm64
cd terraform/station/watershop
terraform init
terraform plan -target=null_resource.collector
terraform apply -target=null_resource.collector
ssh watershop.casparwater.us 'sudo systemctl status collector.service collector-retry.timer --no-pager; sudo ss -ltnp "( sport = :4317 or sport = :4319 )"'
```

Then deploy the Pumphouse and Septic Station senders:

```bash
make -C collector collector.bbb
make -C cmd/edgemon edgemon.bbb
cd terraform/station/pumphouse
terraform init
terraform apply
cd ../septicstation
terraform init
terraform apply
```

Pumphouse and Septic Station retain their disk queues while Watershop is
unavailable. Septic Station previously wrote directly to the same NFS archive;
its local `jsonfile` exporter is removed so only Watershop writes that file.
Confirm fresh timestamps in both NFS metrics archives and
`journalctl -u collector.service` on Watershop after changing the senders.
Pumphouse Monitor is inactive and is not part of this cutover. The former
gateway Terraform remains available for rollback; do not run both collectors
against the archive, and disable the former gateway collector before
reconnecting that machine when it returns.
Restore Pumphouse's gateway endpoint only after that receiver is healthy.
For Septic, stop the Arrow sender before restoring its direct NFS writer.

### Boot recovery

The Watershop collector requires `home-shared.automount`. The network can
report online before a route to the archive exists. Before triggering the
automount, the collector probes TCP port 2049 on the server named by
`home-shared.mount` in `/etc/fstab`. It then checks that both the water and
septic archive directories are writable and backed by NFS. A failed preflight
retries after five seconds. On shutdown, systemd waits for the collector to
stop before unmounting `/home/shared`.

`collector-retry.timer` retries starting the service every minute, with an
additional activation 30 seconds after boot. Starting an already-active service
does not restart it. While the collector is active, the timer normally shows
`running` with no next activation; it rearms when the service becomes inactive.
This covers delayed networking or archive availability
without changing the collector binary or telemetry configuration. It does not
detect an unreachable NFS server while its mount remains active.

For intentional maintenance, stop the timer before stopping the service:

```bash
sudo systemctl stop collector-retry.timer
sudo systemctl stop collector.service
```

Resume automatic recovery with:

```bash
sudo systemctl start collector.service
sudo systemctl start collector-retry.timer
```

Terraform installs and enables both units. Inspect recovery on Watershop with
`systemctl list-timers collector-retry.timer --all --no-pager` and
`journalctl -u collector.service -u home-shared.mount --no-pager`.

## Watershop deployment

Staging uses MinIO on watershop. Production uses Azure native-v2 publication
with a separate service principal for each producer and a read-only identity
for `site-prod`.

### Production state (2026-09-12)

Production is running Watertown `0.165.228` from
`ghcr.io/jmacd/watertown/watertown:prod-arm64`, digest
`sha256:f13fe24accc0b9a5cb900f4ae45fcd43944351aee9a92f5c52844d83912e3df9`.

| Instance | Local generation | Azure container | Timer |
|---|---|---|---|
| `water-prod` | `pond-water-prod-0003` | `water-prod-0003` | 1h, enabled |
| `noyo-prod` | `pond-noyo-prod-0003` | `noyo-prod-0003` | 1h, enabled |
| `septic-prod` | `pond-septic-prod-0003` | `septic-prod-0003` | 1h, enabled |
| `site-prod` | `pond-site-prod-0003` | read-only imports of all three containers | 3h, enabled |

The native-v2 cutover, normal-limit producer/site canaries, and the first
timer-triggered cycle all completed successfully. The active site build after
timer activation was `build-20260912-234140`; it was atomically installed on
watershop and the cloud host. The public root and `/noyo-harbor/` both returned
HTTP 200.

Legacy `-0002` Azure containers and the prior local volumes remain rollback
state. Do not delete or overwrite them as part of routine deployment, and do
not infer that changing a Terraform generation name authorizes their removal.

### Weekly email report

`sitegen` defines the transport-independent `weekly` report in
`config/site.yaml`. The separate `/system/etc/95-email-report` factory sends
that report through Azure Communication Services Email; its endpoint, access
key, and recipient exist only in each deployed instance's mode-0600 env file.

Provision the verified `casparwater.us` sender domain, its `reports` sender
username, and its Linode DNS records:

```bash
cd terraform/station/email
cp terraform.tfvars.example terraform.tfvars
# Set the private Linode token, then:
terraform apply
./verify-domain.sh
```

After Azure reports Domain, SPF, DKIM, and DKIM2 as verified, copy
`email_endpoint` and the sensitive `email_access_key` output into the ignored
Watershop tfvars. Enable staging first:

```hcl
weekly_report_email_instances = ["site-staging"]
weekly_report_email_credentials = {
  endpoint   = "https://..."
  access_key = "..."
  recipient  = "..."
}
```

Apply with production excluded, then send one staging smoke test:

```bash
cd terraform/station/watershop
terraform apply -var deploy_production=false
ssh watershop.casparwater.us \
  '~/watertown/config/scripts/run-email-report.sh site-staging'
```

The enabled instance sends every Monday at 09:00 America/Los_Angeles. Add
`site-prod` only after the staging message is received and the corresponding
Watertown image has been promoted.

### Site analytics via Caddy (opt-in)

Watershop staging uses one dedicated `analytics-staging` pond, with independent
`/analytics/caspar` and `/analytics/noyo` trees. Its ordinary five-minute pond
timer ingests separate Caddy logs, copies changed Parquet inventories from the
last successful `site-staging` build, and renders two bounded reports through
Sitegen at `/analytics/caspar/` and `/analytics/noyo/`. There is no combined
report, collector server, or feature-owned query cache. This staging arrangement
renders directly in the owning pond; it needs no additional publishing import.

Enable it with the ignored Watershop `analytics.auto.tfvars` setting
`staging_analytics_enabled = true`, then plan/apply with
`-var deploy_production=false -var deploy_selfmon=false`. Terraform renders
`config/analytics/site-pond.yaml.tftpl` separately for each site's literal paths,
provisions `pond-analytics-staging-0001` and its MinIO backup bucket, upgrades
Caddy using a checksum-pinned ARM64 package, and installs the beacon routes.
Staging copies of the main/Noyo Sitegen configs contain literal opt-in booleans,
so imported Noyo config does not depend on the publisher's environment.
The shared source configurations and production instrumentation remain disabled.

Original logs under `/var/log/caddy/beacons/staging/{caspar,noyo}` are retained;
they are readable by ingestion but outside every web root. No automatic source
retention or deletion is enabled. Monitor disk usage before extending rollout.
Only the last three generated report builds are retained. Failed refreshes log
errors and publish a no-data/unavailable page for the affected site rather than
republishing stale counts; the main site build and the other report continue.
The failed timer run remains visible to operators.

Production reports run natively on the cloud (Linode) host in its own
`analytics-prod` pond (`~/pond-analytics-prod`), rendered from the same template
with site IDs `caspar-prod`/`noyo-prod` and logs under
`/var/log/caddy/beacons/prod/{caspar,noyo}`. Its five-minute
`pond-native@analytics-prod.timer` copies inventories from the rsynced
`~/watertown/www/current` site-prod build, publishes to
`~/watertown/www/analytics-prod/current`, and Caddy serves that at
`https://casparwater.us/analytics/{caspar,noyo}/`. Backups push to the Azure
container `analytics-prod-0001` using a dedicated `analytics-prod` write
identity. Roll out in order:

1. `terraform/station/azure`: apply (container, identity, role assignment),
   then copy the `analytics_credentials` output into the cloud
   `azure.auto.tfvars.json` as `azure_analytics_credentials`.
2. `terraform/station/cloud`: apply (beacon routes, `/analytics/` handler,
   log directories, pond init, Azure remote, timer). The Linode token comes
   from `li_token` in the ignored `terraform.tfvars` or from `TF_VAR_li_token`.
3. `terraform/station/watershop`: set `production_analytics_enabled = true`
   and apply with `deploy_production=true`. This turns on browser beacons in the
   site-prod and noyo-prod builds. Enable it only after step 2, because before
   then the cloud host has no beacon endpoint.

Deploy a Watertown release supporting `exports[].allow_empty` on each
analytics host before applying the template. A successful query with no
views in the last 30 UTC days renders "No reported data available." and
the timer succeeds. Missing required inputs and ingest, query or publication
errors still fail the run.

The following single-site configurations remain useful for standalone setups
and integration checks:

The collection path is browser beacon -> dedicated Caddy log -> ordinary pond
log ingestion -> pond queries. No analytics server, collector inventory, or
host report-state directory is needed. The checked-in configurations are not
installed or enabled by deployment. Browser instrumentation remains off by
default.

After choosing the owning pond and approving collection, install
`config/caddy/beacons.caddy` as a Caddy snippet definition. Import it outside
the site block, then configure each site's endpoint and private log directory:

```caddyfile
import /etc/caddy/beacons.caddy

example.com {
    log {
        output file /var/log/caddy/access.log
        format json
    }

    import analytics-beacons caspar-staging /_analytics/caspar/view /var/log/caddy/beacons/caspar-staging
    import analytics-beacons noyo-staging /_analytics/noyo/view /var/log/caddy/beacons/noyo-staging

    handle {
        root * /path/to/published/site
        try_files {path} {path}.html {path}/
        file_server
    }
}
```

Keep the existing `/selfmon` and `/monitor` handlers when adapting the Watershop
configuration. Ordinary `try_files` and static serving must be inside the
fallback `handle`, not at site scope where rewriting could happen before the
beacon handler. Validate the complete configuration before reloading Caddy.
The snippet uses built-in Caddy directives; local integration uses Caddy 2.10.2.

Each named beacon logger receives only its endpoint's requests, instead of
also writing them to the ordinary weblog. It removes the complete request
object, response headers, and authenticated user field. Only validated POSTs
receive the selected `page_uri` and `catalog_id` fields; site identity comes
from Caddy configuration, not the client. Unknown query parameters are not
logged. This checks basic payload shape, not catalog membership or humanity.
The browser sends no request body, credentials, referrer, or current-page URL
state. Successful requests return 204 and `Cache-Control: no-store`; this
does not promise an fsync-before-response journal acknowledgement.

Provision log directories outside web roots, writable by Caddy and readable
by the ingestion account. The snippet uses mode 0640 and uncompressed rotated
logs for ordinary `logfile-ingest`. It deliberately does not delete archives:
monitor disk use and approve a source backup/retention policy before production.
Do not silently enable Caddy sampling for page counts.

Apply `config/analytics.yaml` only in the site's writable owning pond:

```sh
export POND=/path/to/owning-pond
export ANALYTICS_LOG_DIR=/var/log/caddy/beacons/noyo-staging
pond apply -f config/analytics.yaml
pond run /etc/analytics-ingest push
pond cat /analytics/daily --format=table
```

For containers, mount that source directory read-only and set
`ANALYTICS_LOG_DIR` to its container-visible path. Schedule the existing ingest
command in the owning pond's periodic workflow; do not ingest or write through
another pond's imported mount. Site/environment source directories and datasets
remain separate; staging uses separate subtrees in one pond as described above.
These single-site example files do not themselves install a timer or owning pond.

Raw source versions live under `/analytics/raw`. The supplied Caddy snippet logs
`ts` as an RFC3339 UTC string (`time_format rfc3339_nano`), and ingestion records
it with `timestamp_unit: rfc3339`. That metadata lets `/analytics/views` declare a
timestamp-local projection (`CAST(ts AS TIMESTAMP)`, full precision) that pond
can verify; `/analytics/daily` groups it by UTC day, site, and canonical page.
Caddy's default fractional Unix-second `ts` cannot be proven timestamp-local, so
logs in that format cannot be read by these configurations; start a new log and
pond generation when switching formats.
The queries contain no replica-local site-ID environment dependency, so imports
can evaluate them under their effective root. Parsed logs use the existing
shared format cache. Daily counts use ordinary `temporal-reduce-series` with
site/page grouping, sharing its incremental cache and late-data handling rather
than introducing an analytics-specific rollup. A query before the first accepted
event may be unavailable; that is not evidence of zero views.

For section classification, configure the main site's instrumentation with:

```yaml
analytics:
  enabled: true
  site_id: caspar-staging  # Must match the site's Caddy logger identity.
  endpoint: /_analytics/caspar/view
  default_section: Static content
  sections:
    /blog: Blog
    /data: Monitoring
    /analysis: Monitoring
    /septic: Monitoring
    /explore: Monitoring
```

For Noyo, use its own site ID/endpoint, `default_section: Noyo`, and no section
overrides. These are configuration examples, not enabled deployment settings.
Sitegen emits `_analytics/pages.parquet` for each independently instrumented site,
with non-null UTF-8 `site_id`, `page_uri`, and `section` columns even when empty.
After successful publication, copy that site's inventory into its owning
analytics pond and install the optional public projection:

```sh
pond copy host:///path/to/published/_analytics/pages.parquet /analytics/pages.parquet
pond apply -f config/analytics-public.yaml
pond cat /analytics/public/daily-sections --format=table
```

Use ordinary data-file copy, not `host+table` or `host+series`: only the current
inventory should classify the reporting window. The query uses the existing
`file+table:///analytics/pages.parquet` cast to read current file content.
These facts then replicate with the pond.
The query emits only UTC day, section, and reported views over the last 30 UTC
calendar days. Unrecognized paths contribute to Other / unclassified without
exposing their names. Classification follows the current inventory: retired
pages move to Other and changed section assignments reclassify displayed history.
Duplicate keys do not multiply counts; conflicting section labels become Other.
A valid zero-row inventory replaces previous classifications and moves retained
views into Other; it does not mean zero activity. Missing or unreadable inventory
is a report error, not an empty inventory.

This prepares the public dataset, not the dashboard. The enclosing site should
import the source ponds, combine their daily section counts, and export only
the public projection to Parquet. Sitegen chart wiring, automated inventory
transfer, and honest freshness/coverage presentation remain pending.
The standalone collector, custom rollup/table
factories, host-state report command, and their service templates and wrapper
mounts have been removed. Remove any experimental `analytics_report` settings
or collector-specific ingestion configuration before using this version.
There is no `ANALYTICS_REPORT_ROOT` or replacement host report store.

Local checks use actual Caddy, a headless browser, and a disposable pond:

```sh
# Caddy must be available, or set CADDY_BIN to its executable.
make test-beacons
```

Staging coverage uses `config/scripts/synthetic-traffic.py` on Watershop
(Python stdlib, Chromium for browser visits). Synthetic views are
indistinguishable from real ones, so use it only against staging. Copy it to a
working directory outside the Terraform-managed checkout:

```sh
mkdir -p ~/analytics-synthetic && cp ~/watertown/config/scripts/synthetic-traffic.py ~/analytics-synthetic/
cd ~/analytics-synthetic
# Real page loads plus direct beacons identical to the script's POST; some go to
# uncataloged /synthetic-unknown/N pages and some are malformed (expect 400).
python3 synthetic-traffic.py send --browser-visits 4 --beacons 400 --invalid 8
# After the next analytics-staging run:
python3 synthetic-traffic.py check
```

`send` reads each site's published catalog and endpoint and appends every
attempt to `ledger.jsonl`. `check` requires: every accepted ledger entry appears
in the Caddy logs (synthetic-unknown pages exactly); Caddy's 204 views up to the
newest ingested view equal `/analytics/<site>/daily` per UTC day and page; and
`public` equals those views per day and section, classified through the pond's
`pages.parquet`. It reads rotated `beacons-*.log` archives too, so a burst over
the 10 MiB roll size (about 29k views per site) also checks rotation and
archived-file ingestion. It exits non-zero on any mismatch.

### Deploy / Update configs

```bash
cd terraform/station/watershop
terraform apply                    # staging and selfmon by default
terraform apply -var deploy_production=true   # + production
terraform apply -var git_ref=my-branch        # Caspar staging with custom branch
terraform apply -var noyo_git_ref=my-branch   # Noyo staging with custom branch
```

Terraform pushes `config/` and env files to the machine.
For each selected instance: `pond init` (no-op if exists) + `pond apply -f /config/<type>.yaml`.
Site content is pulled from git at runtime by `run.sh` — no file push needed.

To preview a staging deployment without selfmon or pond resets:

```bash
terraform plan -var deploy_staging=true -var deploy_production=false \
  -var deploy_selfmon=false -var 'reset_instances=[]'
```

Use the same flags for an approved apply. A replacement of `null_resource.watershop`
reruns the provisioners; it does not replace the host. Review shared scripts
and units separately: their changes are not individual resources in the plan.

`deploy_production=false` skips production pond configuration and timer activation.
Every apply still uploads all of `config/`, reinstalls the shared `pond@.service`,
and reloads the user systemd manager. The next production run uses those scripts
and that unit, including its `ExecStopPost` recorder. Enabling the production
monitor timers and `pond-prod-status.timer` requires a production deployment.

When production is selected, `activate_production_timers` defaults to `true`,
so the apply restores all `-prod` timers after configuration convergence. Set
it to `false` explicitly only for a controlled production initialization or
reset, and restore it to `true` after the seed and normal-limit canaries below
pass.

### Selfmon incremental packs and the daily audit

`selfmon_incremental_packs` defaults to `false`. Publish and install the
Watertown Debian package supporting `pond maintain --incremental-packs` and
the extended full `pond fsck` **before** opting in. On a reviewed Watershop
apply, select Selfmon only (`deploy_selfmon=true`, `deploy_staging=false`,
`deploy_production=false`, `reset_instances=[]`) and set
`selfmon_incremental_packs=true`. The shared upload warning above still
applies. Each opted-in Selfmon deployment requires a successful baseline
check before starting the timers.

The regular tick keeps its one-minute schedule, threshold of 100 and
separate measurement transactions. Maintenance may reuse
complete 4 MiB file pack objects, checking the crossing leaf and tail. It
still fully repacks selected tables. An unchanged length is not proof of
intact historical bytes. A **separate user service** runs full `fsck`
daily at host midnight, with catch-up after downtime. It stops new ticks,
waits for the running tick to finish and checks source leaves and retained
pack objects. The wait, CPU, I/O and exit status belong to the audit unit,
outside `selfmon_io` and `tick.failures`. Record the gap separately when
comparing tick counts.

On Watershop, inspect the two timers and the last audit:

```bash
systemctl --user list-timers --all 'pond-selfmon*@watershop-selfmon.timer'
systemctl --user show pond-selfmon-fsck@watershop-selfmon.service -p Result -p ExecMainExitTimestamp
journalctl --user -u pond-selfmon-fsck@watershop-selfmon.service --since '2 days ago'
```

Success resumes a previously active tick timer. A failed or interrupted
check leaves `~/watertown/state/watershop-selfmon.fsck-hold` in place.
The tick, reboot and Selfmon redeploy all respect that hold. Preserve the
logs and pond, investigate the failure and verify the source data. Never
reset the pond or remove the hold to bypass a failed check.

After operator review and any repair, stop both timers, confirm the audit
service is no longer running, and retry with the tick timer still stopped:

```bash
systemctl --user stop pond-selfmon@watershop-selfmon.timer pond-selfmon-fsck@watershop-selfmon.timer
```

Once ready to retry:

```bash
rmdir ~/watertown/state/watershop-selfmon.fsck-hold &&
  systemctl --user start pond-selfmon-fsck@watershop-selfmon.service
```

After a successful retry, resume with `systemctl --user enable --now
pond-selfmon-fsck@watershop-selfmon.timer pond-selfmon@watershop-selfmon.timer`.
If the baseline failed during an apply, finish the reviewed deploy instead.
To revert to full packing after a clean audit, redeploy Selfmon with the
option off.

### Selfmon I/O diagnostics

Journal ingestion resumes from its saved cursor. The runner no longer
counts the entire retained journal before each ingest. New `_self.jsonl`
rows keep `read.seconds` and `read.ok` null so historical measurements
remain queryable. Compare tick time, CPU, I/O and allocation peaks only
within the same workload; use `pack` phase counters to assess packing.

The [Watershop selfmon performance plan](docs/selfmon-performance-plan.md)
records the `0.309.228` baseline, the next fixes, and how to measure them.

`run-selfmon.sh` emits a structured `selfmon_io` line for each wrapped step,
including the custom Sitegen invocation, and one aggregate line when the tick
exits:

```text
selfmon_io scope=step step=sitegen outcome=ok rchar=... wchar=... syscr=... syscw=... read_bytes=... write_bytes=... cancelled_write_bytes=...
selfmon_io scope=tick instance=watershop-selfmon exit_rc=0 failures=0 rchar=... wchar=... syscr=... syscw=... read_bytes=... write_bytes=... cancelled_write_bytes=...
```

These are per-step or per-tick deltas from `/proc/$$/io`; completed child
processes are included in the parent shell's counters. `rchar` and `wchar`
measure bytes passed through read/write syscalls, including cache hits and
pipes. `read_bytes` and `write_bytes` measure bytes that reached block storage.
`syscr` and `syscw` count read/write syscalls. This requires no systemd
`IOAccounting` or journald configuration.

For the measurement ingests only, selfmon enables `pond::run_phases=debug`.
To inspect the 12 feeds for a completed tick, set the journal window to its
start and finish:

```bash
journalctl --user -u pond-selfmon@watershop-selfmon.service \
  --since "$START" --until "$END" -o cat --no-pager |
  grep -F 'Run phases path=/system/etc/measure/'
```

Each record names the feed and reports non-overlapping elapsed milliseconds:
`open_ms` opens the pond, `begin_ms` starts the transaction, `setup_ms` resolves
the node and config, and `factory_ms` runs the ingest. `local_commit_ms` ends
after local commit bookkeeping; `post_commit_ms` includes tile publication,
hooks and remote work, including pending-push retries on a no-op. A failed
factory reports `abort_ms` instead of commit phases. Compare successful runs
with similar input; the separate `Run summary` still reports overall elapsed
time and peak memory.

For the pre-tick `pond maintain` only, selfmon enables `pond::maintain_phases=debug`.
Use the same tick window to see which maintenance work consumed the time:

```bash
journalctl --user -u pond-selfmon@watershop-selfmon.service \
  --since "$START" --until "$END" -o cat --no-pager | grep -F 'Maintain phase '
```

Compare `elapsed_ms` by **scope and phase together**. For example, `pack/spool`
reports inline bytes spooled and the number of Delta scans; `pack/repack`
reports newly written objects and bytes. `data/root_before` and `data/root_after`
measure content verification separately from `data/compact`; a no-op compaction
needs no `root_after`. An `incomplete` phase did not report success. The
timings cover the named operations, not the entire process.

Each successful Sitegen run also writes its discovery, export, query-execution,
phase, and peak-memory summaries to the service journal and to
`${SELFMON_METRICS_DIR}/.sitegen-last.log`. Failures save the full Sitegen
output there instead. The adjacent `.sitegen-last.json` remains the compact
status, elapsed-time, and peak-memory record consumed by the next tick.

To compare aggregate ticks:

```bash
journalctl --user -u "pond-selfmon@watershop-selfmon.service" --no-pager \
  | grep "selfmon_io scope=tick"
```

Efficiency is evaluated by comparing these counters at similar input volumes
after retention has reached steady state. Tick bytes, syscall counts, and
runtime should plateau rather than rise with transaction history.

Exclude the first tick after deploying a pond binary that includes
watertown#224, and the first tick after the pond's `cache/` directory is lost,
from these comparisons. That tick has no materialization checkpoints yet, so
each `materialize-*` node checks its whole target against source history. It
also seals the backlog of rollup data older than a day. Expect one slow tick
with `materialize-series: verifying ... lower_us=None` warnings. Later ticks
should not log them. If that tick fails with `was not advanced`, the existing
target was already inconsistent; see
[Repairs that do not need a reset](#repairs-that-do-not-need-a-reset).

### Reset an instance

```bash
# 1. Erase S3 bucket
config/scripts/reset.sh terraform/station/watershop/env/water-staging.env

# 2. Wipe volume + re-init (terraform)
cd terraform/station/watershop
terraform apply -var 'reset_instances=["water-staging"]'
```

### When a reset is the only repair

A pond has no `rm`: `pond` exposes no delete/truncate for a file it has already
committed (`emergency` offers only `erase-bucket`). `logfile-ingest` likewise has
no re-baseline subcommand — only `b3sum`, `push`, and `pull`. So for the failures
below there is no in-place fix, and `reset_instances` above is the only lever.
Reach for it directly instead of trying to repair pond state by hand.

**`logfile-ingest` prefix verification failure.** The tick logs, per source file:

```
Active file <name>.jsonl grew from <N> to <M> bytes but prefix changed
  (host root <hash>) - checking for rotation
ERROR Factory 'logfile-ingest' execution error: ... Prefix verification failed
  for <name>.jsonl: expected blake3=<a>, got blake3=<b>.
  File may have been rotated during ingestion.
Error: Transaction aborted: Execution failed for factory 'logfile-ingest'
```

This means the host file was rotated/replaced without matching the mknod's
`archived_pattern`, so the pond holds a stale pre-rotation segment that is not a
prefix of the current host file. The guard is correct — it refuses to splice
unrelated data onto the old segment — but the abort is permanent until the state
is reset. Confirm before resetting, by comparing the two directly:

```bash
pond cat /measure/<name>.jsonl > /tmp/pondcopy
cmp /tmp/pondcopy /var/log/watertown-selfmon/<instance>/<name>.jsonl
# diverging at byte ~1 (not at the recorded size) == disjoint, needs a reset
```

Note the selfmon reset also wipes `/var/log/watertown-selfmon/<instance>`, so the
host-side JSONL history is discarded too and ingest genuinely restarts empty.
That is deliberate: replaying old rows can reintroduce a stale schema.

**A stalled ingest can hide for weeks.** This failure only surfaces once the
relevant `pond run .../measure/<name> push` step actually runs. If a config change
enables ingest steps that were previously dormant, the first tick can surface a
divergence dating back months. Check the *first* occurrence before assuming a
recent deploy caused it:

```bash
journalctl --user -u "pond-selfmon@<instance>.service" --no-pager \
  | grep "Prefix verification failed" | head -2
```

### Repairs that do not need a reset

These failures also repeat on every tick and never repair themselves, but each
has an in-place fix. Both need a pond binary that includes watertown#224.

**`materialize-series` rejects a retroactive change.** The tick logs
`materialize-series: target <path> was not advanced ... rejects retroactive
changes`. A source already copied into the target has changed at or before the
target's watermark, usually because an input was re-ingested or a row landed
exactly at the watermark. If the message also says `source version(s) were
removed or replaced`, source rows the target already holds have disappeared.
The selfmon sources (`/measure/<name>.jsonl`) do not match the archived names
logfile-ingest gives rotated files, so rotating `${SELFMON_METRICS_DIR}/*.jsonl`
causes exactly this. Do not rotate those files. No target rows or progress were
published. Pond cannot delete the target, so either:

1. restore the source if the change was a mistake; the next tick then passes, or
2. retarget: in `config/watershop-selfmon.yaml`, change the `materialize-*`
   node's `target` to a new path (for example `/metrics/perf.r2.series`), update
   every consumer of the old path (the rollup `in_pattern`s), and redeploy so
   `pond apply` updates the node. The next tick rebuilds the new target from the
   whole source, and rollup caches rebuild once. Expect one slow tick. The old
   target is left unused.

**`logfile-ingest` refuses a record without a usable timestamp.** The tick logs
`logfile-ingest: refusing to ingest <host file> into <pond path>: the JSON
record at byte offset <N> ... has a missing or unusable '<field>' timestamp`.
Nothing was written and the file's ingest offset did not advance, so later
records in that file are blocked too. Broken (unparseable) JSON lines are only
skipped with a warning; this error means a well-formed record lacks its
timestamp. Inspect it, fix the producer, then correct that record in the host
file; the next tick ingests from the same offset:

```bash
tail -c +$((N + 1)) /var/log/watertown-selfmon/<instance>/<name>.jsonl | head -1
```

### Status freshness and failed runs

`/monitoring.html` uses Watertown's `monitor_status` shortcode to show sensor
readings and the reasons for each check. Site builders need `0.325.248` or
later before pulling this page. For failed or overdue jobs, see
[Watershop Selfmon](http://watershop.casparwater.us/selfmon/index.html).

In `status.json`, `generated_at` records the last evaluation against committed
data. Water, septic and Noyo publish after each commit, and
`pond-monitor@<instance>.timer` reevaluates the last commit every five minutes
with `run-monitor.sh`, independently of producer ticks.
The read-only monitor and Selfmon probes share the host lock for the pond
they read. Writers hold it exclusively through maintenance so vacuum cannot
remove files from an active reader's snapshot. A monitor waiting more than
two minutes fails visibly and leaves the last report intact. A measurement
probe waits up to ten minutes. Inspect `journalctl --user -u 'pond-monitor@*'`
for evaluation failures.
`run.json` is written by systemd after the service exits, including image-pull,
ingest and maintenance failures. The first failure alarms until the next
successful run. Neither publishing a report nor finishing a run changes the
sensor observations. A stopped schedule leaves the timestamps unchanged.

Staging serves these files directly from `/var/www/monitor`. On Watershop,
`pond-prod-status.timer` copies only the three producer reports and four run
outcomes to the cloud host every five minutes, independently of `site-prod`.
Inspect `journalctl --user -u pond-prod-status.service` for transfer failures.
The `Site build` check still describes the published pages.

Roll out a Watertown image supporting `pond run --read-only` before applying
the Watershop configuration for each tier. For production, wait for
`pond-prod-status.service` to succeed, then apply `terraform/station/cloud`
to switch Caddy from build snapshots to the live files at the same URLs.

### Production generation cutover

Do not use `reset_instances` for production. Terraform rejects production
reset targets because an in-place reset destroys rollback state. A production
repair that requires a new pond identity must instead use a new numeric
generation for all four local volumes and all three Azure containers.

1. Provision the new Azure containers and identities, configure the new
   `-NNNN` volume/container names, and apply with production timers disabled.
2. Pull the promoted immutable build:

   ```bash
   ~/watertown/config/scripts/pond.sh water-prod --pull-image
   ```

3. Seed each fresh producer explicitly. The initial snapshot is expected to
   exceed the ordinary 64 MiB burst, so the override is scoped to this command
   and is never placed in an env file:

   ```bash
   POND_IGNORE_LIMITS=1 ~/watertown/config/scripts/run.sh water-prod
   POND_IGNORE_LIMITS=1 ~/watertown/config/scripts/run.sh septic-prod
   POND_IGNORE_LIMITS=1 ~/watertown/config/scripts/run.sh noyo-prod
   ```

   If source ingestion already committed locally but publication failed,
   retry only the pending publication:

   ```bash
   POND_IGNORE_LIMITS=1 ~/watertown/config/scripts/pond.sh water-prod push azure
   ```

4. Seed the fresh site imports and atomically deploy the result:

   ```bash
   POND_IGNORE_LIMITS=1 ~/watertown/config/scripts/run.sh site-prod
   ```

5. Run every producer and the site once without an override. Confirm changed
   work remains below its normal limiter, unchanged pushes are acknowledged
   no-ops, site pulls are incremental, and the cloud symlink/public endpoints
   are current.
6. Enable timers through Terraform with
   `-var activate_production_timers=true`. Verify the immediately triggered
   cycle finishes successfully and each timer has its next scheduled
   activation.

The initial override authorizes only full seed transfer. It is not evidence
for normal efficiency; the subsequent no-override producer and consumer cycle
is the release gate.

### Instances

| Instance | Type | Timer interval | Remote |
|----------|------|---------------|--------|
| water-staging | water | 1h (5min during trial) | `s3://water-staging-0002` |
| noyo-staging | noyo | 1h | `s3://noyo-staging-0002` |
| septic-staging | septic | 1h | `s3://septic-staging-0002` |
| site-staging | site | 3h | pulls the three staging MinIO buckets |
| water-prod | water | 1h | `az://water-prod-0003` |
| noyo-prod | noyo | 1h | `az://noyo-prod-0003` |
| septic-prod | septic | 1h | `az://septic-prod-0003` |
| site-prod | site | 3h | read-only pulls of the three production Azure containers |

### Five-minute water-staging trial

`water_staging_five_minute_ingest` defaults to `false`. On a reviewed
staging-only apply, set it to `true` with `deploy_selfmon=false`,
`deploy_production=false` and `reset_instances=[]`. Review the shared
configuration upload as described above. The `pond@water-staging` timer
ingests the entire feed every five minutes. Its run report covers ingestion
and post-commit work. `pond-water-staging-upkeep.timer` refreshes the image
and runs maintenance hourly under the same lock, without writing `run.json`.
The read-only monitor still evaluates idle periods. Production ingestion
stays hourly and both site builds stay on their three-hour schedules.

Compare a day with the hourly baseline: pressure observation to publication
delay, gaps, overlapping runs, CPU, I/O and backup operations. If the writer
falls behind, set the flag back to `false` and repeat the staging apply.
It drains upkeep and restores the combined hourly job without a pond reset.

### Diagnostics

Check timer & service status

```
# Overview of all pond timers and services
 systemctl --user list-timers 'pond@*'
 systemctl --user status 'pond@water-staging' 'pond@noyo-staging' 'pond@septic-staging' 'pond@site-staging'
```

Check recent logs per pond:

```
 # All pond activity, most recent first
 journalctl --user -u 'pond@*' --no-pager -n 50

 # One specific pond (e.g. water-staging)
 journalctl --user -u 'pond@water-staging' --no-pager -n 30

 # Errors only across all ponds
 journalctl --user -u 'pond@*' -p err --no-pager -n 50
```

Check if timers are firing:

```
 # Shows last trigger time and next scheduled run
 systemctl --user list-timers 'pond@*-staging*'
```

Check containers ran successfully:

```
 # Recent podman container exits (they use --rm so only failures may linger)
 podman ps -a --filter 'status=exited' --format '{{.Names}} {{.Status}}'
```

Deeper dive:

```
 # Follow logs live for a specific pond
 journalctl --user -u 'pond@site-staging' -f

 # Logs since last reboot/reset
 journalctl --user -u 'pond@water-staging' --no-pager -b
```
