# From a published build to a verified deployment

Proposal, 2027-01-02 (UTC) · [0102 overview and outcomes](README.md) · [Earlier deployment plan](../0101-deployment/plan.md)

## What the operator does

Start with `deploy`. The question is usually "what is running?" Sometimes
it is "did the change I made yesterday actually reach production?" Answer
both before asking the operator to understand Terraform, Podman, package
tags or the systemd units on a particular host.

The command examples below describe the **proposed interface**. The
[current CLI](../../../cmd/deploy/main.go) already has live write commands.
In particular, its install and promote commands can change a host today.
Use the [operations guide](../../../README.operations.md#collector-inventory)
for current behavior.

### Inspect

Keep the three collectors and two Watertown tiers in promotion order.
Show the release selected for the next start, the build actually observed,
the deployed configuration revision and any action needed. For example,
these are illustrative values during a rollout:

```text
Service     Instance       Selected     Observed     Config    Status
collector   septicstation  0.167.0-4    0.167.0-4    a1b2c3d   running
collector   pumphouse      standalone   0.166.0      d4e5f6a   running
collector   gateway        standalone   0.166.0      d4e5f6a   running
watertown   staging        0.335.274    0.335.274    f7a8b9c   latest, all jobs OK
watertown   production     0.335.274    mixed        d4e5f6a   waiting for site-prod
```

`deploy status` expands the rows. Include Selfmon alongside staging as an
independent consumer of `latest`, and show the cloud runtime separately
from Watershop production. Preserve `deploy status watershop` as an alias
for the gateway. Distinguish a disabled job from one that should have run.

- **Collectors:** inspect the executable of the running service PID,
  version, installed package, Debian architecture, source revisions and
  service outcome. A package sitting beside a standalone process is inactive.
- **Watertown:** show each enabled job's start and end time, build,
  configuration and result. Show a running job as running and an idle
  timer with its last result and next due time. A cached download, a
  successful updater or a maintenance-only run cannot certify ingestion.
- **Health:** distinguish deployment failure, stale observations, sensor
  alarms and unreachable hosts. Keep other rows visible and return a
  nonzero status for failed checks. Preserve the last known success with
  its time; never present it as a fresh observation.
- **Local use:** `--local` reads checkout information without contacting
  hosts, registries or providers. `deploy doctor` explains prerequisites,
  target identity, missing or partial state and access failures. Keep the
  existing deployment checkout and fixed SSH destination safeguards.

### Promote a build

```text
deploy install collector septicstation 0.167.0-4
deploy promote collector septicstation
deploy promote collector pumphouse
deploy promote watertown staging
```

The argument to `promote` is the **source**. Each invocation advances one
destination. The operator can observe it for as long as needed before the
next promotion. Show the source evidence, destination, previous and next
builds, unchanged configuration, affected jobs, expected interruption and
rollback choice before confirmation. Reject unknown services, terminal
sources, skipped steps and stale evidence. An identical deployment is a
reported no-op.

Suppose staging ran A successfully and CI publishes B while the operator
is reviewing A. The reviewed candidate still identifies A by digest. If
the source selection or qualifying evidence has changed, stop for a new
review. Never substitute B at execution time. A build promotion needs no
edit to a versions file and no Terraform apply.

### Apply a configuration change

Commit the change in Caspar Water. Select a revision and a destination.
Review the resulting change, then explicitly authorize that plan:

```text
deploy plan watertown staging --ref <caspar-commit>
deploy apply <plan-id>
deploy plan watertown production --ref <same-tested-commit>
deploy apply <production-plan-id>
```

The production plan shows production-specific rendering and the differences
from staging. A collector configuration change uses the same flow with a
station as destination. Keep the installed build unless the operator
separately promotes a compatible one. If a release requires both changes,
show both as a coordinated operation requiring explicit approval and a
tested recovery path.

The CLI is the first approval surface. A GitHub button could later submit
the same reviewed operation. Either way the operator approves a specific
change, not whatever `main` or `latest` happens to mean at execution time.

For example, start production on build A with configuration X. Promote
build B from staging: production becomes **B + X**. Apply a reviewed
timer change Y: production becomes **B + Y**. Rolling back just the timer
returns to **B + X**. The history must explain all three choices without
asking the operator to reconstruct them from tags or timestamps.

### Inspect history and recover

```text
deploy history watertown production
deploy rollback watertown production <deployment-id>
```

Show the last change, who or what requested it, what succeeded, and the
last verified build/configuration pair. Rollback previews the target pair,
checks data compatibility and records a new deployment. Preserve both the
failed attempt and recovery. Reverting a Git commit and redeploying it
remains a separate way to undo a configuration change.

## Which system owns which decision

| Owner | Responsibility |
|---|---|
| Watertown GitHub Actions | Build, qualify and publish versioned Watertown artifacts. Identify their source and architecture. |
| Caspar Water GitHub Actions | Publish Watermon, qualify deployment tooling and produce reproducible bundles from committed Caspar configuration. |
| Caspar Water Git | Define service topology, promotion order, channel policy, scripts, templates, units and configuration. Keep the Watertown submodule pin a separate, deliberate source decision. |
| Terraform | Provision hosts, network, storage, identities, permissions and shared prerequisites. Retain authoritative infrastructure state per root. |
| `deploy` and the host updater | Verify artifacts, choose or advance a release, apply configuration to one target, record the operation and reconcile it with observed results. |
| Host runners and systemd | Resolve one release at job start, run it, report its identity and outcome, and collect process and timer evidence. |

The operator promotes builds and commits configuration. Git stores the
policy that staging follows `latest`; the release history records which
build that resolved to. Terraform state describes the resources it manages.
Neither a Terraform state file nor a registry tag is evidence of a running
process. Retire the prototype's optional version field in
[`collectors.yaml`](../../../terraform/collectors.yaml) after importing
any existing choices and reconciling them with the hosts. Retain the
architecture and destination checks.

### Three records

1. **Published release.** Service, version, source repository and full
   revision, successful publishing run, manifest digest and per-architecture
   package digests. Include the Sparkplug revision for Watermon. For
   Watertown, associate the separately published architecture manifests with
   the same source build. Fail on missing provenance, conflicting artifacts
   for one identity or an unsupported architecture.
2. **Deployment.** Unique operation ID, UTC times, actor or automatic policy,
   target, previous selection, proposed build and config identities,
   approval, steps completed, outcome and recovery reference. Include the
   Caspar commit, bundle digest, nonsecret rendered settings identity,
   required runtime and content references. Record secret version references
   only. Keep tokens, environment contents and Terraform state out of reports.
3. **Observation.** Host, job or service, actual build and config, invocation
   ID, start/end, result and time. Record publication and backup results
   separately where applicable. Associate each observation with its selection.
   Keep sensor freshness and the existing `status.json` and `run.json`
   semantics independent of deployment history.

Keep an append-only deployment history outside Git with a durable copy
independent of the target host and operator checkout. Start with one
versioned record per operation and append events under its ID. Choose the
backing store and restore procedure before enabling writes. A fresh
operator machine must be able to recover the last approved selection even
after losing the target. Keep a local activation record for boot and
reconciliation; scheduled jobs continue on the last verified release
during a control-plane outage.

### A change in progress

1. Inspect the source and destination. Prepare a plan with immutable inputs,
   the expected prior selection, actions, verification criteria and expiry.
2. After approval, serialize changes for that destination, recheck the
   expected state and record intent durably. Refuse concurrent or stale
   plans. Automatic `latest` updates use the same path under their policy.
3. Download into temporary storage, verify the release and compatibility,
   and prepare recovery before changing the selection. Interrupted downloads
   leave the old release usable.
4. Activate once. For timer jobs distinguish **selected**, **running**,
   **verified** and **failed**. Report pending jobs by name and deadline.
   Keep the prior verified selection available until verification finishes.
5. On interruption, compare the journal, host selection and observed
   process or run ID. Resume the same operation or report exactly what
   needs repair. A lost SSH reply does not authorize a second restart.
   A failed history write after activation is a visible, unresolved
   operation; reconcile it before the next change.

## Side-by-side Watertown

Use the [published Debian package](https://github.com/jmacd/watertown/blob/f2c0fa20a7faf9d5a15e50a961753ba584bee87a/crates/cmd/Cargo.toml#L33-L84)
as the delivery format. Today `dpkg -i` replaces `/usr/bin/pond` and the
system vendor files. That works for one version per host. Watershop needs
two versions at once and must retain an older one for rollback.

### Install once, select separately

For example, preserve the package layout under a version directory:

```text
/opt/watertown/releases/0.335.274/usr/bin/pond
/opt/watertown/releases/0.335.274/usr/share/watertown/vendor/
/opt/watertown/releases/0.331.255/usr/bin/pond
/opt/watertown/releases/0.331.255/usr/share/watertown/vendor/
/opt/watertown/channels/latest      -> ../releases/0.335.274
/opt/watertown/channels/production  -> ../releases/0.331.255
```

- Resolve `pond-deb` once by digest. Check package name, architecture,
  version, source, integrity and the publisher's signature. Validate OS
  dependencies, available space and expected files. Unpack into a private
  staging directory on the same filesystem, without globally installing
  the package. Check `pond --version` and render a page using the bundled
  assets. Reject a different digest under an existing version.
- Publish complete, read-only release directories by rename. Restrict
  writes to the installer. Replace a channel pointer atomically. At the
  start of each job, resolve the concrete paths once and use the matching
  `WATERTOWN_VENDOR` for every subprocess. Fail on a missing release or
  incomplete assets rather than mixing versions with a system install.
- A job pins its runtime and configuration through cleanup and recording.
  Retain releases referenced by running jobs, the current selections,
  approved pending operations and rollback records. Garbage collection
  must prove a release is unused before removal.

### Release policy

**Selfmon and staging** share the latest qualified Watertown build.
One Watershop updater checks for a newer successful main publication on
a timer, independently of the one-minute Selfmon tick. Resolve the package
for the host, install it once and advance `latest`. Exclude PR builds.
Show available versus selected versions, the last check and any failure.
If refresh fails, retain the working release and report failed refresh
separately from the next job's result. An explicit hold must survive a
restart and prevent an automatic update from undoing a rollback.

**Watershop production** advances only by approval. Require a recent,
successful normal run for every enabled staging job on the same build,
including the site build and enabled analytics. Check staging configuration
identity and compatibility with the destination configuration. Show mixed,
missing, failed or overdue runs. A successful probe, cached package or
Selfmon run cannot stand in for staging. Record Selfmon health separately.
Production jobs adopt the selected build on their next scheduled starts.

**Cloud production** currently uses a native package updated from
`DEB_CHANNEL=prod` by [cloud provisioning](../../../terraform/station/cloud/cloud.tf).
Inventory `site-prod`, `analytics-prod` and their timers, including which
host actually publishes the public site. Keep one publisher. The proposed
default is a separate approval after Watershop verification. Resolve the
cloud architecture's package from the same build. Decide whether to combine
approvals before changing the cloud updater; do not silently add cloud to
`deploy promote watertown staging`.

During migration, [the current image probe](../../../cmd/deploy/watertown.go)
and the native probe must identify which runtime each job actually used.
An image digest and a Debian package digest identify different artifacts.
Use the existing production version to establish native parity, then
require a successful **native** staging run before promoting a native
build. Transfer each target to one updater at a time. Disable its old
refresh path before enabling the new one, retaining the old runtime for
an explicitly approved return.

### Moving existing ponds

The [container wrapper](../../../config/scripts/pond.sh) currently supplies
both a filesystem layout and isolation. Replace each dependency explicitly:

| Today | Native equivalent and check |
|---|---|
| `/pond` in a named volume | Discover the real volume mountpoint and pond identity. Use a quiesced, verified copy for rehearsal. Preserve transaction sequence, remote identity and pending work at cutover. |
| `/data` | Resolve the correct NFS archive for water or septic. Check the mount and grant read-only access to the ingest job. |
| `/config` and `host://` sources | Resolve the selected bundle. Render host paths only in filesystem fields, including persisted factory configuration. Preserve pond paths, URLs and public links. |
| `/monitor`, `/www` | Preserve per-instance report directories, site build output, atomic publication, permissions and fallback to the last good build. |
| `/beacons`, `/published` | Use the correct Caddy logs and a single resolved site inventory for the duration of an analytics run. |
| Podman environment and limits | Restrict each unit's user, writable paths, credentials, network access and memory. A staging job must have no production write authority. |

Trace [the native runner](../../../config/scripts/pond-native.sh),
[scheduled jobs](../../../config/scripts/run.sh), [monitor](../../../config/scripts/run-monitor.sh),
[email](../../../config/scripts/run-email-report.sh), [analytics](../../../config/scripts/run-analytics.sh),
[Selfmon](../../../config/scripts/run-selfmon.sh), [its probes](../../../config/scripts/measure-pond.sh)
and [daily audit](../../../config/scripts/run-selfmon-fsck.sh). Include
manual commands, Terraform initialization and recovery scripts. Replace
direct `/usr/bin/pond` calls and Podman volume lookups as each consumer
moves. Preserve reader/writer locks, audit holds, exit reporting and timer
cadences. A disabled or held instance stays disabled or held.

Drain the old writer and its readers before switching storage. Compare
the final committed state, backups, rendered inputs and source offsets.
Allow only one writer to the real pond and one publisher per destination.
If the new runtime has committed writes, prove that the previous runtime
can open the current data before switching back. Never resume a stale
copy over newer commits. Preserve original archives and backup generations;
use the [production recovery procedure](../../../README.operations.md#production-generation-cutover)
when a data migration is required.

## One collector at a time

Keep the [Watermon workflow](../../../.github/workflows/watermon.yml)
and the prototype's [installer](../../../cmd/deploy/install.sh) as the
starting point. Collectors take explicit releases; publication alone
leaves all three stations running their current build.

| Source | Destination | Evidence required |
|---|---|---|
| Operator-selected published release | `septicstation` (arm64) | Verify native device access after the previous ARMv7 executable, BME280 readings and a complete Modbus sweep. |
| `septicstation` | `pumphouse` (armhf) | Match the running packaged release and source revisions. Verify sampling, Sparkplug and the independent `edgemon` process. |
| `pumphouse` | `gateway` (arm64 on Watershop) | Verify both archive mounts, listener ownership and delivery for both senders. Keep the former gateway disabled. |

Promote the same release manifest across architectures, selecting the
destination's verified `.deb` rather than copying the source executable.
A standalone binary reporting an upstream version cannot identify a
published package. Refuse mismatched running/installed identities, partial
package state, conflicting source metadata or missing rollback material.

Stage the package, config and unit before interrupting sampling. Validate
the service user, configuration and old recovery path. Keep queues and
device permissions intact. Restart only the chosen service when needed.
Verify a stable PID, executable and package version. Restore the previous
unit, configuration and package or standalone binary on failed activation;
report failure even after successful restoration. Surface forced shutdown,
restart loops and failed recovery distinctly.

Before touching a sender, verify the existing receiver. After each change,
check new observations, sampling gaps, queue drain and duplicates. Water
on `4317` must reach the water archive and InfluxDB; septic on `4319` must
reach only its own archive. A missing mount must block local fallback writes.
Carry forward [0101's readiness and interruption cases](../0101-deployment/plan.md#3-make-the-next-update-and-the-failed-update-routine).
Qualify `edgemon` separately, including its capabilities, before retiring
its local build. Watermon promotion leaves it alone.

## Applying a configuration change

Today a [Watershop apply](../../../README.operations.md#deploy--update-configs)
can upload all of `config/`, replace shared scripts and reload units even
when production is excluded. The collector also shares the Terraform root.
Until isolation is demonstrated, treat every shared upload as a production
operation. A staging flag alone is insufficient.

1. Inventory and privately back up authoritative Terraform state. Rehearse
   the [0101 ownership split](../0101-deployment/plan.md#2-give-each-deployment-one-owner)
   on copies. Move the gateway collector out of routine pond plans. Separate
   host provisioning, staging, Selfmon, public production and cloud inputs,
   credentials and approvals. Compare old and new plans for duplicate
   ownership, replacement, reset and unintended restarts.
2. Build a reproducible, versioned Caspar bundle from an exact reviewed
   commit. Include scripts, templates, unit sources and configuration.
   Render target settings separately. Show changed files, unit actions,
   `pond apply` effects, timers and publication destinations before approval.
   Keep runtime requirements explicit and publish compatible builds first.
3. Install bundles side by side. Give each target its own selection and
   units or drop-ins. Include `ExecStopPost` and its recorder in the job's
   selection. Cleanup may retire only that target's units. Keep data,
   queues, environment secrets, holds and published output outside bundles.
4. Apply the reviewed bundle only to the selected target. Reuse the tested
   bundle for production with reviewed production settings. Track site
   content revisions separately from scripts and runtime. Require distinct
   approval for shared host changes such as Caddy, keys or mounts.
5. Verify that MinIO staging, Azure production, Selfmon's local data and
   cloud publication stay separate. A config-only collector change uses
   the installed package without another binary upload. A build-only change
   leaves the active configuration, content refs and timer definitions intact.

## Delivery and acceptance

Each step has a stopping point. Demonstrate failure and recovery on
disposable fixtures before asking for permission to change a live target.

| Step | Demonstration required to proceed |
|---|---|
| 1. Two native builds | Extract two published packages on disposable Debian. Run both versions and their Sitegen assets. Switch one channel mid-job. Confirm the old job finishes on its original files, the next job changes and rollback works offline. Reject corrupted, incomplete and wrong-architecture packages. |
| 2. Inventory and history | Reconcile a mixed fleet of standalone, packaged, container and native jobs. Exercise failed inspection, stale evidence, concurrent approval, interruption before and after activation, retry and recovery from a new operator checkout. |
| 3. Isolated configuration | Change a staging script, unit and recorder. Run staging and production. Prove the production build, script, recorder, credentials, timers, collector PID and published pages stayed unchanged. Repeat for Selfmon and a station-only change. |
| 4. Native migration | Rehearse on copies, with publication and real backup writes disabled. Compare inputs, outputs, monitor reports, vendor assets and permissions. Then migrate Selfmon and staging under separate approvals. Observe normal ticks, upkeep, audit and a complete site cycle. |
| 5. Watershop production | Bootstrap the current production version before changing it. Verify native parity, then separately promote the proven staging build. Observe all enabled jobs, backup, status delivery and public pages. Demonstrate recovery with compatible data. |
| 6. Collector adoption | Rehearse first install, upgrade, no-op, configuration-only change, interrupted transfer, failed start and rollback. Verify receiver readiness first. Approve and observe one station at a time in promotion order. |
| 7. Cloud and retirement | Agree on cloud approval, migrate its consumers and rehearse rollback. Inventory remaining tag, image and global binary consumers. Retire obsolete paths only after their replacements are verified. |

The collector work can proceed independently once its own isolation and
recovery checks pass. Record the observed builds, configuration identities,
timings and outcomes at each step. Recovery from the December outage
exposed a [cold archive scan and monitor lock timeout](https://github.com/jmacd/watertown/issues/275).
Include DNS, actual host address, NFS access, both receiver ports, MinIO
and failed timers in diagnostics. Keep ingestion performance work with
Watertown.

### Retirement and open decisions

- **Release history:** choose its durable location, permissions, retention
  and backup owner. Demonstrate restoration before relying on it for a
  live promotion.
- **Approval:** define freshness limits per job, required evidence for
  optional jobs and how an operator holds a failed `latest` rollout.
  Confirm whether cloud advances independently or with a production approval.
- **Retirement:** replace all consumers of `prod-<arch>`, including the
  cloud Debian updater, before retiring Watertown's
  [promotion workflow](https://github.com/jmacd/watertown/blob/f2c0fa20a7faf9d5a15e50a961753ba584bee87a/.github/workflows/promote.yml).
  Preserve rollback artifacts. Keep normal build and publication workflows.
  [Caspar CI](../../../.github/workflows/ci.yml) still uses a container
  image; changing fleet runtime alone does not retire that image.

Finish by updating the [operations guide](../../../README.operations.md),
the [outcome record](README.md) and the [planning index](../README.md#january-2027).
An operator should be able to start with `deploy`, explain the last
change, independently promote a build or apply a configuration change,
and recover the previous working deployment without rebuilding software
or resetting a pond.
