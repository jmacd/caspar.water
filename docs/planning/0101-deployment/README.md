# 0101 - Package the collectors and separate staging from public deployment

**Partial** · First record: 2026-12-24 (UTC)

Can we deploy a change to `run.sh` on staging, watch a scheduled production
run use the previous script, then promote exactly what we tried? Can we
update a station's configuration without building or replacing its collector?
Both decisions should be visible in the deployment plan.

## Original documents

| Document | First record (UTC) | Purpose |
|---|---|---|
| [From a collector release to a public deployment](plan.md) | 2026-12-24 | GitHub Actions packages, deployment ownership, failure recovery and acceptance checks |

## Starting point and outcome

[The collector cutover](https://github.com/jmacd/caspar.water/commit/ebaa2787d568d2c1d276c0f5dcdbb6ae8d631f9a)
was deployed during the gateway outage. Pumphouse and Septic Station
readings reached their separate NFS archives on Watershop. Water readings
also reached InfluxDB. The first Septic upload stopped collection and
timed out partway through replacing the executable. The transfer was
resumed and verified, and the revised deployment staged a new executable
before restarting. [PR #91](https://github.com/jmacd/caspar.water/pull/91)
was open at the [reviewed revision](https://github.com/jmacd/caspar.water/tree/e397ec37afca9e8d1eaf26b607b31c759af4a0ab).
The five findings from that review are the starting point for this proposal.

**2026-12-24 UTC — [Cutover observations and acceptance checks](plan.md#cutover-observations-2026-12-24-utc).**
Pumphouse and Watershop timed out on shutdown during separate deployments.
Only the Pumphouse restart interrupted water sampling. The well-depth chart
showed a dip at the gap that disappeared on zoom. The archive contains
the same depth on either side. The note compares the published data at
two zoom levels and records how to check the next rollout.

[Watertown 0107, section 7](https://github.com/jmacd/watertown/blob/4e628d54d08fcc198847e062970d29b6913117fb/docs/planning/0107-cleanup-dec-2026/debt-ledger.md#7-casparwater-deployment)
left script promotion open. Caspar [#84](https://github.com/jmacd/caspar.water/pull/84)
added deployment fixtures and [#86](https://github.com/jmacd/caspar.water/pull/86)
documented the shared upload. [Watertown 0108](https://github.com/jmacd/watertown/blob/4e628d54d08fcc198847e062970d29b6913117fb/docs/planning/0108-five-minute-water-monitoring/README.md#first-implementation)
records the public monitoring rollout and the separate staging trial.
This effort belongs in Caspar Water, which owns the station builds,
Terraform, scripts and units.

**2026-12-29 UTC — Watermon packaging.** The
[Actions workflow](../../../.github/workflows/watermon.yml) builds the
[Debian packages](../../../README.operations.md#watermon-debian-packages)
from the Sparkplug pin in `52ca790` and Collector upgrade in `8b8686b`, or
their successors. One OCI manifest groups the three architectures and
their build records. Publication requires a successful `main` build.
OTel dependency updates remain manual. The Septic host reports `arm64`
Debian and currently runs an ARMv7 executable.

[Branch run 2](https://github.com/jmacd/caspar.water/actions/runs/52448865993)
qualified all three packages at `1d8aafd`, including interrupted queue
recovery and routing to separate archives on amd64.

**2026-12-29 UTC — [Read-only inventory](../../../README.operations.md#collector-inventory).**
`deploy` reported three standalone collectors running 0.166.0. The station
versions remain unpinned. `deploy doctor` distinguished the collector-only
Watershop state from a full deployment and identified missing local Azure
and email state. Cloud state and Linode read access were present.

**2026-12-29 UTC — [First publication](https://github.com/jmacd/caspar.water/actions/runs/52459566773).**
Run 4 published Watermon `0.167.0-4` from `89aa437` for arm64, armhf and
amd64 under GHCR manifest
`sha256:7e5daf268fc5cd53d635dbdc92115540e84142a3e33a121c2799859e82337304`.

**2026-12-31 UTC — [Watershop image selection](../../../README.operations.md#watershop-image-promotion).**
`deploy` reports the two Watertown tiers alongside the collectors. A staging
promotion pins the digest used by the staging jobs for future production
runs. Deployment of the new wrappers and the first live promotion remain
to be verified. The tiers still share scripts and configuration.

**2026-12-31 UTC — [Collector promotion](../../../README.operations.md#collector-promotion).**
The operator can select a Watermon release on Septic Station, then promote
the running release to Pumphouse and from there to the gateway on Watershop.
The installer switches the existing service with a drop-in and attempts to
restore the previous release on failure. The existing Terraform roots still
provision local binaries.

Package upgrade and rollback rehearsal, `edgemon` packaging and station
adoption remain open. Record isolated staging and public promotion separately.

**2027-01-02 UTC — [0102: Deploy](../0102-deploy/README.md)** takes up
the operator workflow, collector adoption and configuration isolation.
It proposes side-by-side native Watertown releases in place of the
Watershop container pin described above.

Previous: [0100 Wat accrual accounting](../0100-wat-accrual-accounting/README.md) · [Planning history](../README.md#december-2026) · Next: [0102 Deploy](../0102-deploy/README.md)
