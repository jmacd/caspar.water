# From a collector release to a public deployment

Proposal, 2026-12-24 (UTC) · [Effort 0101 and prior work](README.md)

**Build once in GitHub Actions.** An operator chooses a published package,
a destination and a configuration. Staging and production can run different
releases on Watershop. Publishing a package leaves every host alone.

## 1. Package the collectors in GitHub Actions

**Next session:** start in [repository CI](../../../.github/workflows/ci.yml),
the [Collector Builder manifest](../../../collector/build.yaml) and
[edgemon](../../../cmd/edgemon/Makefile). Deliver a package and demonstrate
installation and rollback in a disposable environment before touching live
Terraform state. Keep the current senders and receiver running.

| Destination | Current executable | Package to qualify |
|---|---|---|
| Watershop | Linux ARM64 `collector.arm64` | `watermon` for arm64 |
| Pumphouse | Linux ARMv7 `collector.bbb` and `edgemon.bbb` | `watermon` and `edgemon` for armhf, including the existing ping capability |
| Septic Station | ARMv7 `collector.bbb` on an ARM64 BeaglePlay | Check the installed Debian architecture and device access; qualify a native build separately from the transport change |
| Former gateway | Linux amd64 `collector.linux` | Retain a verified rollback artifact while this host is a fallback |

1. Use a clean checkout with the pinned `opentelemetry-mqtt-sparkplug`
   submodule, the repository's Go toolchain and the pinned OpenTelemetry
   Collector Builder. Generate the distribution from `build.yaml` in an
   isolated workspace per target. Record the resolved module versions.
   **Review finding 5:** the [Makefile](../../../collector/Makefile) deletes
   the shared `build/` after each target. A combined or parallel build can
   lose its inputs. As the deployments switch to packages, retire the local
   cross-compilation recipes. Any remaining developer targets must work
   together and in parallel.
2. Produce versioned Debian packages. Follow [Watertown's Debian publishing
   precedent](https://github.com/jmacd/watertown/blob/4e628d54d08fcc198847e062970d29b6913117fb/.github/workflows/rust-ci.yml#L537-L572):
   publish to GHCR as OCI artifacts only after all target jobs pass on
   `main`. Give each
   Caspar revision its own version even when the upstream collector version
   stays fixed. Publish a manifest with source commit, architecture, package
   version, digest and checksum. Keep the previous release retrievable.
3. On pull requests, build and install the packages without publishing.
   Check architecture, component inventory, rendered receiver configuration
   and a synthetic Arrow round trip to separate temporary archives. Use
   fixtures for hardware in CI; the Atlas pH receiver opens its I2C device
   during construction. Verify real hardware on the named station during
   an approved rollout. Keep credentials, queues, site configuration and
   service activation outside the packages.

**Exit:** from a clean checkout with no local Go build, fetch the selected
package by digest, verify it, install, upgrade and roll back. Reject wrong
architecture or checksum before replacing anything. Promote the same bytes.
Retire Terraform's local binary paths as each consumer moves to the packages.

## 2. Give each deployment one owner

**Review finding 1:** [the collector resource](../../../terraform/station/watershop/collector.tf)
participates in every full Watershop plan. Even a staging or Selfmon change
requires a local ARM64 binary and the production InfluxDB token. With both
present it can restart live collection. `-target` works in one direction:
it can select the collector, but it cannot isolate an ordinary staging apply.

There is an older problem even if the collector is extracted. A
[Watershop apply](../../../terraform/station/watershop/watershop.tf) uploads
all of `config/`, reinstalls shared units and reloads systemd. Both tiers'
[pond jobs](../../../config/systemd/pond@.service) then use the new `run.sh`
and `record-run.py`. `deploy_production=false` filters the instance list.
The next public job still picks up a staging edit.

Move the Watershop collector into its own Terraform root and state first.
Keep the station roots independent. Split the pond and host operations
below, sharing source modules but giving each its own state, inputs, plan,
credentials and approval:

| Operation | May change |
|---|---|
| Collector deployment | The selected station or Watershop receiver's package, configuration and system units. Only the water receiver needs an InfluxDB writer credential. |
| Staging | Selected MinIO-backed instances, staging runtime, timers and preview output |
| Selfmon | Its native runtime, update and audit jobs, local state and dashboard |
| Public production | Approved Azure-backed instances, production runtime and timers, status delivery and publication to the cloud |
| Host provisioning | Shared prerequisites, deploy keys and Caddy configuration, with a separate reviewed apply for each host |

Separate the files as well as the state. Publish one versioned Caspar bundle
of scripts, unit sources, templates and pond configuration. Install it into
immutable release directories. Render environment-specific settings separately
and keep private inputs out of bundles and plan output. Give each tier its
own active release and instance-specific units or drop-ins. Pin each run,
including `ExecStopPost`, to one release. Follow the paths through
[pond.sh](../../../config/scripts/pond.sh), its `/config` mount,
[run.sh](../../../config/scripts/run.sh), monitor and email jobs, native
updaters and [unit cleanup](../../../config/scripts/cleanup-stale-pond-units.sh).
Cleanup may retire only units owned by that deployment. Keep volumes,
archives, monitor reports, queues, holds and published builds outside releases.

Record the bundle digest, compatible Watertown image or Debian version,
content revisions and rendered configuration identity for each promotion.
Publish the required Watertown runtime first. Verify the actual image digest
or installed package: `pond.sh` refreshes mutable tags and the native updater
runs on its own schedule. Exercise the candidate in staging, then require
explicit approval to promote that bundle to production. Review public
content refs and cloud publication separately. Keep staging credentials and
destinations distinct from production, including SSH access to the cloud.
A staging plan and apply must work without production secrets or a local
collector build. A collector plan must work without pond credentials.

**Exit:** extend the [deployment fixtures](../../../config/scripts/deployment_fixture.py)
with two installed revisions. Change a script and unit on staging, run both
tiers, and prove production still executes the old script and recorder.
Compare active releases, timers, collector PID, Caddy and public output before
and after. Repeat for Selfmon alone. Promote the staged digest, then switch
back without rebuilding, resetting a pond or changing a station.

## 3. Make the next update and the failed update routine

**Finding 2 — configuration-only updates.** [Septic Terraform](../../../terraform/station/septicstation/septicstation.tf)
uploads `collector.new` on a binary change and consumes it on every restart.
The next YAML-only change has no staged binary. An early failure in the
`chown && chmod && mv` chain can also leave the old binary running while
the apply reports success. [Pumphouse](../../../terraform/station/pumphouse/pumphouse.tf)
still stops both services before uploading in place.

Use one installer for both stations. Fetch and verify a changed package
while the old process continues to run. Stage and validate configuration
and units before switching them. A configuration-only update checks the
installed version and skips the binary transfer. Report each failed step,
restore the previous working release if activation fails, and return failure
even when recovery succeeds. Exercise a fresh install, unchanged reapply,
YAML-only, unit-only and package-only changes, interrupted transfer, failed
installation and retry after a partially completed switch.

**Finding 3 — archive protection.** The [receiver unit](../../../terraform/station/watershop/collector.service.tftpl)
checks only `water_data_dir`. Generate mount dependencies and preflight
checks for both `water_data_dir` and `septic_data_dir` from the same paths
used by the [exporters](../../../terraform/station/watershop/collector.yaml.tftpl).
Verify NFS, directory writability for rotation and existing file writability
as the service user. In a disposable fixture, remove or make each archive
read-only in turn. Require a visible failure and no local fallback writes.
With a shared process, either failed preflight delays both feeds; both
stations must retain queued readings during recovery.

**Finding 4 — startup and readiness.** Enable the retry timer before the
first start attempt, as in the [former gateway setup](../../../terraform/station/gateway/setup_script.sh).
A failed mount dependency can prevent the process from starting at all.
After restart, require the expected process to stay up and own **both**
listeners within a finite deadline. Exercise a delayed mount, a busy port
and invalid configuration. A failed apply must identify the failing check.
Verify automatic recovery after the mount returns without another apply.

## 4. Move the live installations deliberately

1. Inventory the authoritative state for each Terraform root, installed
   versions, running units, paths and last successful observations. Back up
   state privately. Rehearse the ownership transfer on copies, including
   provisioner-only resources. Review both old and new plans for unintended
   replacements, duplicate owners, restarts and resets. Stop on discrepancies.
2. Establish separate release paths using the currently deployed bytes.
   Prove staging isolation before approving any public change. Keep the
   previous public runtime available through a successful scheduled run.
3. With separate approval, verify the receiver first, then one sender at a
   time. Keep one writer per archive and preserve queue identity and contents.
   Confirm new Pumphouse readings on `4317` in `casparwater.json` and InfluxDB,
   and new BME280 and complete Modbus readings on `4319` in `septicstation.json`
   only. Allow a full Modbus sweep (37 registers, 15 seconds between reads).
   Check archive timestamps before waiting for pond ingestion and publication.
4. If a check fails, restore the previous package, configuration and units
   for the affected target. Drain or account for queued and in-flight batches
   before changing writers. Keep the old gateway disabled and Pumphouse
   Monitor inactive. Verify resumed measurements and public status delivery.

Update the [operations guide](../../../README.operations.md) with the proven
commands and replace local build and targeted-apply instructions. Record the
release IDs, approvals, observations and rollback result in the [effort
history](README.md) and update the [index](../README.md) with the same outcome.

## Cutover observations, 2026-12-24 UTC

**Stopping the sender and stopping the receiver had different effects.**
The systemd journals and the NFS archive give us two cases for the
[update and recovery checks](#3-make-the-next-update-and-the-failed-update-routine).
Times below are UTC, eight hours ahead of Caspar on December 23.

| Event | What happened to the measurements |
|---|---|
| Pumphouse changed its Arrow endpoint. The old process timed out on shutdown at 03:02:52; the new collector was ready at 03:03:55. | Well depth, pressure, chlorine and tank level went **188 seconds** between readings instead of 30. The disk queue can replay collected samples, but the station cannot sample while stopped. |
| Watershop restarted to add the Septic listener. Systemd requested a stop at 03:20:45 and killed the old process at 03:22:45. | Pumphouse kept sampling. Its archive has all four signals at the usual cadence across the receiver outage. |

Through 16:46 UTC, those four signals had no further gaps or duplicate
timestamps, including across file rotation and several Arrow connection
resets. By 16:49 UTC, all 86 Septic sweeps since the final station restart
had reported all 37 registers. Each tier completed 13 runs of each producer
and four site builds. For Pumphouse, check `collector` and `edgemon`;
the old `supruglue` firmware service is unused.

For the next rollout, stage downloads before interrupting sampling. Record
the old process's exit result as well as the new process's readiness.
Investigate why shutdown stalled with a live Arrow stream and with an
unreachable destination. Flag a forced kill even when `restart` succeeds.
Exercise receiver-only and sender restarts separately. Compare source
timestamps across rotated files, count duplicates and measure the longest
interval per signal. Require continuous sampling across a receiver restart;
report any sender interruption explicitly.

### The 7 p.m. well-depth dip

The operator saw a brief downward spike near **7 p.m. PST on December 23**
that disappeared on zoom. In the rotated `casparwater-2026-12-24T06-50-39.377.json`
archive all 35 well-depth readings from 02:50 to 03:10 UTC were **42.5915 m**
to four decimal places. The last reading before the gap was at 03:01:17.393
and the first after it at 03:04:25.079. Depth during that interval is unknown.

Compare the [24-hour view](https://casparwater.us/data/well-depth.html#t=1798038000000,1798124400000)
with the [20-minute view](https://casparwater.us/data/well-depth.html#t=1798080600000,1798081800000).
Both select one-minute data in the published manifest examined on December 24.
The [one-minute export](https://casparwater.us/data/water/reduced/well-depth/data/res=1m/year=2026/month=12/day=24/data.parquet)
has no row at 03:02 and null average, minimum and maximum at 03:03. The
03:00 ten-minute and hourly buckets both have 42.5915 m for all three
statistics. The valid one-minute values span 38.045–42.623 m in the wide
view and are constant in the narrow view.

**Likely display cause, pending reproduction.** The deployed
[line and area marks](https://github.com/jmacd/watertown/blob/4e628d54d08fcc198847e062970d29b6913117fb/crates/sitegen/assets/vega-shared.js#L167-L183)
set `invalid: null`. [Vega-Lite 6.5.0](https://github.com/vega/vega-lite/blob/v6.5.0/src/invalid.ts#L24-L30)
interprets that as showing invalid values at zero or the scale minimum.
Changing the vertical scale alone could therefore change the apparent dip.
The [hover calculation](https://github.com/jmacd/watertown/blob/4e628d54d08fcc198847e062970d29b6913117fb/crates/sitegen/assets/chart.js#L1092-L1102)
can substitute a neighboring value.

Use this interval as a regression case for the shared chart renderer.
Check the line, min/max band and tooltip at both widths with a missing
minute, a null minute and a real low reading. Show the gap as missing,
preserve the real low and leave the archive unchanged.
