# Caspar Water planning history

Each numbered folder follows one effort from the original proposal to the
evidence of what changed. For current procedures, see [Wat](../../cmd/wat/README.md)
and [operations](../../README.operations.md).

## December 2026

| No. | First record (UTC) | Effort | Outcome |
|---|---|---|---|
| 0100 | 2026-12-23 | [Wat: accrual accounting and an annotated Class D report](0100-wat-accrual-accounting/README.md) · [Statement workflow and receipt paths](0100-wat-accrual-accounting/execution.md#working-through-a-statement) | Partial |
| 0101 | 2026-12-24 | [Package the collectors and separate staging from public deployment](0101-deployment/README.md) | Partial |

## January 2027

| No. | First record (UTC) | Effort | Outcome |
|---|---|---|---|
| 0102 | 2027-01-02 | [Deploy: promote builds and apply committed configuration](0102-deploy/README.md) · [Operator workflow, native releases and migration](0102-deploy/plan.md) | Proposed |

## Adding to the history

Caspar Water follows [Watertown's planning convention](https://github.com/jmacd/watertown/blob/3de995a9d2b17bd02195fcfbcc8b2b2afbb9ee09/docs/planning/README.md#adding-to-the-history)
with its own numbering. **Numbers below 0100 are reserved for backfilling
earlier Caspar Water work.** Leave existing documents in place until their
history is traced. Use the next free number above the latest new effort for
new work. Never renumber a folder.

- Use `docs/planning/NNNN-description/`. Keep the proposal, designs,
  investigations and retrospective for one effort together. A later redesign
  gets a new number and links in both directions.
- In the folder's `README.md`, introduce the decision, link the original
  documents and cite the earliest surviving record in UTC. Order this index
  by that date. Maintain previous, index and next links as entries are added.
- Start at **Proposed**. Update the introduction and this table together as
  evidence warrants **Partial**, **Implemented**, **Superseded** or **Reverted**.
  Use **Record** for an investigation. Distinguish commits, merges, deferrals
  and deployments. Preserve the original documents' dated claims.
