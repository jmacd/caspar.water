"""Render a private, read-only Wat cost preview with Watertown host Sitegen."""

import argparse
import calendar
import json
import shutil
import subprocess
import tempfile
from datetime import date
from functools import partial
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from itertools import groupby
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]

# Only these formal accounts may appear. All display text comes from the
# public site, never from local chart comments, payment records or payees.
ACCOUNTS = {
    "408.1": ("Property taxes", "Property Taxes", "#2c5875",
              "This is the share of property tax attributed to utility plant. "
              "A tax installment covers several months. The books spread that cost over "
              "the period it covers, even when the payment comes partway through."),
    "615": ("Electricity", "Power", "#d58626",
            "Pumps lift water from the well and move it through treatment. "
            "Power bills can change with both the price of electricity and the amount "
            "of water pumped. A higher cost alone does not tell us which one changed."),
    "640": ("Materials", "Materials", "#809d45",
            "Chlorine is a treatment supply. The same invoice can cover both supplies "
            "and the operator's time. Splitting them keeps the cost of the chemical "
            "separate from the cost of running the treatment system."),
    "650.1": ("Water testing", "Contract Water Quality and Testing Work", "#886495",
              "Sample collection and laboratory analysis help establish that the water "
              "meets quality requirements. Tests occur on different schedules, so a "
              "quarter without a testing charge does not mean testing has stopped."),
    "650.2": ("Contract operations", "Other Contract Work", "#15857e",
              "The operator checks the treatment equipment and keeps the system running. "
              "At a billing cutoff, work already performed can be recorded as an expense "
              "and a payable. Paying that invoice later clears the payable."),
    "684": ("Insurance", "Insurance", "#aa573d",
            "A single premium can cover a whole year. The unexpired coverage is prepaid "
            "insurance, an asset. Each month a portion becomes expense. "
            "This is why this chart can look steady even when payments are infrequent."),
}


def month_start(d):
    return d.replace(day=1)


def month_end(d):
    return d.replace(day=calendar.monthrange(d.year, d.month)[1])


def months_between(start, end):
    month = month_start(start)
    while month <= end:
        yield month
        if month == month_start(end):
            break
        month = date.fromordinal(month_end(month).toordinal() + 1)


def sample():
    return {
        "from": "2021-01-15", "through": "2023-03-31",
        "monthly_cents": {
            month.isoformat()[:7]: dict(zip(ACCOUNTS, (
                18000 + 140 * i, 6000 + 850 * (i % 6), 3000 if i % 2 else 0,
                11000 if i % 3 == 1 else 0, 16000 + 1000 * (i // 6), 14500 + 800 * (i // 12)
            )))
            for i, month in enumerate(months_between(date(2021, 1, 15), date(2023, 3, 31)))
        },
    }


def money(cents):
    dollars, pennies = divmod(abs(cents), 100)
    return f"{'-' if cents < 0 else ''}${dollars:,}.{pennies:02d}"


def link(code):
    name, _, color, _ = ACCOUNTS[code]
    return (f'<a href="/{code.replace(".", "-")}.html">'
            f'<i style="background:{color}"></i>{code} &middot; {name}</a>')


def table(headings, rows):
    head = "".join(f'<th scope="col">{h}</th>' for h in headings)
    body = "".join(f'<tr><th scope="row">{label}</th>'
                   + "".join(f"<td>{money(value)}</td>" for value in values)
                   + "</tr>" for label, values in rows)
    return (f'<div class="ledger" tabindex="0"><table><thead><tr>{head}</tr></thead>'
            f'<tbody>{body}</tbody></table></div>')


def chart(quarters, codes):
    # Stack signed amounts on either side of a common zero baseline.
    data = [(label, [values[c] for c in codes]) for label, values in quarters]
    low = min(sum(min(0, v) for v in amounts) for _, amounts in data)
    high = max(sum(max(0, v) for v in amounts) for _, amounts in data)
    scale = 100 / (high - low or 1)
    bars = []
    for label, amounts in data:
        left = right = -low
        segments = []
        for code, amount in zip(codes, amounts):
            if not amount:
                continue
            name, _, color, _ = ACCOUNTS[code]
            if amount < 0:
                left += amount
                start = left
            else:
                start = right
                right += amount
            segments.append(
                f'<span title="{name}: {money(amount)}" style="left:{start * scale:.4f}%;'
                f'width:{abs(amount) * scale:.4f}%;background:{color}"></span>')
        bars.append(f'<div class="bar"><span>{label}</span><div>{"".join(segments)}</div>'
                    f'<strong>{money(sum(amounts))}</strong></div>')
    return '<div class="chart">' + "".join(bars) + '</div>'


def render(source, data, synthetic):
    if set(data) != {"from", "through", "monthly_cents"}:
        raise ValueError("Unexpected cost report fields")
    start, end = date.fromisoformat(data["from"]), date.fromisoformat(data["through"])
    rows = data["monthly_cents"]
    months = list(months_between(start, end))
    if not months or sorted(rows) != [m.isoformat()[:7] for m in months]:
        raise ValueError("Incomplete month coverage")
    for values in rows.values():
        if values.keys() != ACCOUNTS.keys() or any(type(n) is not int for n in values.values()):
            raise ValueError("Expected exactly the approved CPUC accounts in integer cents")

    def totals(period):
        return {c: sum(rows[m.isoformat()[:7]][c] for m in period) for c in ACCOUNTS}

    def dates(period):
        return f"{max(start, period[0])} to {min(end, month_end(period[-1]))}"

    def statement(periods):
        amounts = [totals(period) for period in periods]
        lines = [(link(c), [a[c] for a in amounts]) for c in ACCOUNTS]
        lines.append(("Total", [sum(a.values()) for a in amounts]))
        return table(["CPUC account"] + [dates(p) for p in periods], lines)

    quarters = []
    for (year, quarter), group in groupby(months, lambda m: (m.year, (m.month - 1) // 3 + 1)):
        period = list(group)
        full = len(period) == 3 and period[0] >= start and month_end(period[-1]) <= end
        quarters.append((f"{year} Q{quarter}" + ("" if full else " *"), totals(period)))
    years = [list(group) for _, group in groupby(months, lambda m: m.year)]
    complete = [m for m in months if m >= start and month_end(m) <= end]
    comparison_table = ""
    if len(complete) >= 24:
        prior, latest = complete[-24:-12], complete[-12:]
        comparison_table = "## Two comparable years\n\n" + statement([prior, latest])

    def comparison(codes):
        if not comparison_table:
            return "A year-over-year comparison needs 24 complete months."
        before, after = [sum(totals(p)[c] for c in codes) for p in (prior, latest)]
        delta = after - before
        percent = f" ({delta / before:+.1%})" if before > 0 else ""
        return (f'<div class="summary"><div>{dates(latest)}<strong>{money(after)}</strong></div>'
                f'<div>{dates(prior)}<strong>{money(before)}</strong></div>'
                f'<div>Change<strong>{money(delta)}{percent}</strong></div></div>')

    coverage = (f"**Closed coverage:** {start} through {end}. "
                "An asterisk marks a partial quarter or month. "
                "A zero means no net cost was posted in that category.")
    badge = "Illustrative data" if synthetic else "Local draft · Not approved for publication"
    nav = (f'<link rel="stylesheet" href="/finance.css">\n\n'
           f'<nav class="finance"><b>Caspar Water</b><small>{badge}</small>'
           '<a href="{{ base_url /}}">Costs</a><a href="/statement/">Accounts</a>'
           '<a href="/billing/">Billing</a></nav>')

    def page(template, title, target, **fields):
        body = (HERE / template).read_text().format(coverage=coverage, **fields)
        (source / target).write_text(f'---\ntitle: "{title}"\n---\n{nav}\n\n{body}')

    (source / "accounts").mkdir()
    page("index.md", "The cost of water", "index.md", comparison=comparison(ACCOUNTS),
         chart=chart(quarters, ACCOUNTS),
         legend='<div class="key">' + "".join(map(link, ACCOUNTS)) + '</div>')
    page("statement.md", "Where the money goes", "statement.md",
         comparison_table=comparison_table, year_table=statement(years))
    page("billing.md", "How billing works", "billing.md")
    for code, (name, formal, _, story) in ACCOUNTS.items():
        monthly = []
        for m in months:
            label = m.strftime("%B %Y") + (" *" if m < start or month_end(m) > end else "")
            monthly.append((label, [rows[m.isoformat()[:7]][code]]))
        page("account.md", f"{code} {name}", f'accounts/{code.replace(".", "-")}.md',
             name=name, code=code, story=story, formal=formal, comparison=comparison([code]),
             chart=chart(quarters, [code]), monthly=table(["Month", "Net expense"], monthly))
    for asset in ["site.yaml", "finance.css"]:
        shutil.copyfile(HERE / asset, source / asset)


class Preview(SimpleHTTPRequestHandler):
    def end_headers(self):
        self.send_header("Cache-Control", "no-store")
        self.send_header("Referrer-Policy", "no-referrer")
        self.send_header("Content-Security-Policy", "default-src 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' data:")
        super().end_headers()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--pond", required=True)
    parser.add_argument("--sample", action="store_true")
    parser.add_argument("--port", type=int, default=8810)
    args = parser.parse_args()
    if args.sample:
        data = sample()
    else:
        data = json.loads(subprocess.check_output([
            "go", "run", "-mod=readonly", "./cmd/wat", "--config", "wat/wat.yaml",
            "billing", "costs", "--accounts", ",".join(ACCOUNTS),
        ], cwd=ROOT))
    with tempfile.TemporaryDirectory(prefix="wat-finances-") as tmp:
        source, www = Path(tmp) / "input", Path(tmp) / "www"
        source.mkdir()
        www.mkdir()
        render(source, data, args.sample)
        subprocess.run([str(Path(args.pond).resolve()), "run", "-d", str(source), "host+sitegen:///site.yaml",
                        "--", "build", str(www / "finances"), "--strict"], check=True, cwd=source)
        with ThreadingHTTPServer(("127.0.0.1", args.port), partial(Preview, directory=www)) as server:
            print(f"Preview: http://127.0.0.1:{server.server_port}/finances/ (Ctrl-C to stop)", flush=True)
            try:
                server.serve_forever()
            except KeyboardInterrupt:
                pass


if __name__ == "__main__":
    main()
