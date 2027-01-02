# 0102 - Deploy: promote builds and apply committed configuration

**Proposed** · First record: 2027-01-02 (UTC)

Can I see what ran on staging, promote that build to production, and
later change a timer without also upgrading the software? If the next
run fails, can I tell which change took effect and put it back?

The operator uses one command, [`deploy`](../../../cmd/deploy). **Promote
builds. Commit configuration changes.** Keep the two decisions separate
and record both in deployment history.

| Service | How a build reaches each destination |
|---|---|
| Watermon collector | Choose a release for Septic Station. Promote from there to Pumphouse, then from Pumphouse to the gateway on Watershop. |
| Watertown | Selfmon and staging follow the latest published release. Promote the build that succeeded on staging to Watershop production. |
| Cloud Watertown | Keep its existing production selection until it has an explicit replacement. Decide separately when it advances. |

## Read the plan

[From a published build to a verified deployment](plan.md) · 2027-01-02 (UTC)

- [What the operator does](plan.md#what-the-operator-does)
- [Which system owns which decision](plan.md#which-system-owns-which-decision)
- [How two native Watertown versions coexist](plan.md#side-by-side-watertown)
- [How a collector advances one station](plan.md#one-collector-at-a-time)
- [How configuration reaches just one target](plan.md#applying-a-configuration-change)
- [How we migrate, verify and recover](plan.md#delivery-and-acceptance)

**First milestone:** On a disposable Debian host, run two versions of
`pond` with their own Sitegen assets. Advance one selection while a job
is running, then roll back. This needs neither a live pond nor a change
to a station.

## Starting point and outcome

[0101](../0101-deployment/README.md) established the package pipeline and
the need to isolate staging from production. [Watermon 0.167.0-4](https://github.com/jmacd/caspar.water/actions/runs/52459566773)
was published for three architectures. The deployment branch added
[five-instance inventory and a Watershop image pin](https://github.com/jmacd/caspar.water/commit/362764f81d53635c11598d86588a3724442a2f60)
and [one-hop collector installation](https://github.com/jmacd/caspar.water/commit/2dd9be09d50731e1b9b3ac10b74342465e95654a).
[Branch CI](https://github.com/jmacd/caspar.water/actions/runs/52899394727)
passed. These are prototypes; neither write path was exercised on a live
target during this investigation.

On 2026-12-31 UTC the three collectors reported standalone `0.166.0`.
On 2027-01-01 UTC Watershop's native Selfmon binary and cached staging
image matched the latest published `0.335.274`; the cached production
image was `0.331.255`. The installed wrappers still used registry tags.
Cached images establish availability; the proposed run records establish
what each scheduled job used.

The new decision is to use the same published native Watertown package
format throughout the fleet and let Caspar Water own selection. The
side-by-side installer, independent configuration rollout, deployment
history and live migration remain proposed. Record each rehearsal and
approved cutover here, including the rollback result. Keep current
procedures in [operations](../../../README.operations.md#collector-inventory).

Previous: [0101 Deployment](../0101-deployment/README.md) · [Planning history](../README.md#january-2027) · Next: none yet
