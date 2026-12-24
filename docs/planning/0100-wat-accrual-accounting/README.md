# 0100 - Wat: accrual accounting and an annotated Class D report

**Proposed** · First record: 2026-12-23 (UTC)

A contractor finishes work in December and receives payment in January.
Which year's expenses include the work? Where does the unpaid amount appear
on December 31? Which water bill includes it? The operator, the Commission
and a customer should be able to follow the same figures to three different
answers.

## Original documents

| Document | First record (UTC) | Purpose |
|---|---|---|
| [From the Wat prototype to monthly accrual books](plan.md) | 2026-12-23 | Accounting decisions, migration of the private books, delivery order and acceptance criteria |
| [Follow a December invoice through the report](annotated-report.md) | 2026-12-23 | A worked design for the report, account annotations and customer tour using invented figures |

## Starting point and outcome

At [the opening revision](https://github.com/jmacd/caspar.water/tree/a066a9c780d8b7cd236316b718bad6e3ea3ceb68),
the [Wat prototype](../../../cmd/wat/README.md) already had
[billing evidence](https://github.com/jmacd/caspar.water/commit/395e235608fa04b0ba067a08a67ace2460152f94),
[service history and dated shares](https://github.com/jmacd/caspar.water/commit/f1bb9dfd88239bc8d336234501f9b4f431148e1f),
[annual journals](https://github.com/jmacd/caspar.water/commit/9b2659de5bcf7a4ff3a4b6120af996e1fae7a3dc),
[posting locks](https://github.com/jmacd/caspar.water/commit/59ea7e153bb9f43f593486359022efe889318a04)
and [selected accruals](https://github.com/jmacd/caspar.water/commit/3a38fc478f9ab9e4e7fcc6076e3bf4c9f627287b).
The [account-renaming design](../../../cmd/wat/account-renaming-design.md)
explains why changes to historical evidence need explicit review.

The [local finance preview](https://github.com/jmacd/caspar.water/commit/9c0928da749131d3c4004005bbc46e3c9208e8ae)
demonstrated [independent checks on private aggregates](https://github.com/jmacd/caspar.water/commit/2317c75dba8a609a305d9ceea203d3168f2cc895).
The [draft site and launcher were removed](https://github.com/jmacd/caspar.water/commit/10e343ca87f356a31da814654411a97e9309cff4).
Wat retains the [closed-period JSON export](../../../cmd/wat/README.md#export-costs-and-financial-statements-for-closed-billing-periods).
The monthly close, conversion of the real `./wat/` books, Class D reporting
and public guide are proposed here. Record delivery, private acceptance and
publication separately; keep private evidence in the private repository.

Related Watertown work: [0027 SQL-derived tables](https://github.com/jmacd/watertown/tree/3de995a9d2b17bd02195fcfbcc8b2b2afbb9ee09/docs/planning/0027-sql-derived)
· [0056 Sitegen and the Caspar site](https://github.com/jmacd/watertown/tree/3de995a9d2b17bd02195fcfbcc8b2b2afbb9ee09/docs/planning/0056-sitegen)
· [0104 External programs as factories](https://github.com/jmacd/watertown/tree/3de995a9d2b17bd02195fcfbcc8b2b2afbb9ee09/docs/planning/0104-exec-factory)

Previous: none yet · [Planning history](../README.md#december-2026) · Next: [0101 Deployment](../0101-deployment/README.md)
