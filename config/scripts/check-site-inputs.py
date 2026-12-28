#!/usr/bin/env python3
"""Check deployment inputs with the actual pond and sitegen parsers, without live data."""

import os
from pathlib import Path
import shutil
from string import Template
import subprocess
import tempfile

import yaml


ROOT = Path(__file__).resolve().parents[2]
CONFIG = ROOT / "config"


def check_resources(pond, path, stop, env):
    # apply validates every input in order before touching a pond. An empty
    # final file stops it at that boundary, before attaching live remotes.
    result = subprocess.run([pond, "apply", "-f", path, stop], env=env,
                            capture_output=True, text=True)
    if result.returncode == 0 or f"{stop}: no YAML documents found" not in result.stderr:
        raise RuntimeError(f"Validating {path}:\n{result.stdout}{result.stderr}")
    print(f"Validated {path.name}", flush=True)


def walk_routes(routes):
    for route in routes:
        yield route
        yield from walk_routes(route.get("routes", []))


def render(pond, work, name, config, sources, mount, env):
    host = work / name
    shutil.copytree(sources, host / mount)
    routes = config.setdefault("routes", [])
    routed_collections = set()
    for route in walk_routes(routes):
        if route["type"] == "content":
            routed_collections.add(route["content"])
        if "page" in route and not (host / route["page"].lstrip("/")).is_file():
            raise ValueError(f"{name}: missing route source {route['page']}")
    for partial in config.get("partials", {}).values():
        if not (host / partial.lstrip("/")).is_file():
            raise ValueError(f"{name}: missing partial {partial}")

    content = set()
    for stage in config.get("content", []):
        if stage["name"] in routed_collections:
            pages = list(host.glob(stage["pattern"].lstrip("/")))
            if not pages:
                raise ValueError(f"{name}: empty content pattern {stage['pattern']}")
            content.update(pages)

    # Quick builds have no exports to expand template routes. Give every
    # remaining Markdown file (including partials and unused pages) a real
    # page job so sitegen reads its frontmatter and expands its shortcodes.
    markdown = set(host.rglob("*.md"))
    if not markdown:
        raise ValueError(f"{sources}: no Markdown found")
    extra = []
    for i, page in enumerate(sorted(markdown - content)):
        slug = f"ci-input-{i}"
        routes.append({"type": "static", "name": slug, "slug": slug,
                       "page": "/" + page.relative_to(host).as_posix()})
        extra.append(slug)
    (host / "ci-site.yaml").write_text(yaml.safe_dump(config, sort_keys=False))
    output = work / f"{name}-html"
    if name == "caspar" and env.get("CASPAR_PREVIEW"):
        output = Path(env["CASPAR_PREVIEW"])
        output.mkdir()
    subprocess.run([pond, "run", "-d", host, "host+sitegen:///ci-site.yaml",
                    "--", "build", output, "--quick"], env=env, check=True)
    for slug in extra:
        if not (output / slug / "index.html").is_file():
            raise ValueError(f"{name}: sitegen did not render {slug}")
    print(f"Rendered {name}: {len(markdown)} Markdown sources", flush=True)


def main():
    pond = os.environ.get("POND_BIN", "pond")
    with tempfile.TemporaryDirectory(prefix="site-inputs-") as tmp:
        work = Path(tmp)
        env = dict(os.environ, POND=str(work / "pond"), POND_INSTANCE="ci",
                   MONITOR_OUTPUT_DIR=str(work / "monitor"), SELFMON_METRICS_DIR=tmp,
                   ANALYTICS_LOG_DIR=tmp, HYDRO_KEY_ID="ci", HYDRO_KEY_VALUE="ci",
                   S3_ENDPOINT="http://127.0.0.1:9000", S3_REGION="us-east-1",
                   S3_ACCESS_KEY="ci", S3_SECRET_KEY="ci",
                   AZURE_STORAGE_ACCOUNT="ciaccount", AZURE_CLIENT_ID="ci",
                   AZURE_TENANT_ID="ci", AZURE_CLIENT_SECRET="ci")
        for prefix, bucket in [("", "ci"), ("WATER_", "water-ci"),
                               ("NOYO_", "noyo-ci"), ("SEPTIC_", "septic-ci")]:
            env[prefix + "S3_URL"] = "s3://" + bucket
            env[prefix + "AZURE_URL"] = "az://" + bucket
        subprocess.run([pond, "init", "--birthplace", "ci-site-inputs"], env=env, check=True)
        stop = work / "end-of-parse.yaml"
        stop.touch()
        analytics = work / "analytics-site.yaml"
        analytics.write_text(Template((CONFIG / "analytics/site-pond.yaml.tftpl").read_text())
                             .substitute(site="caspar", title="Caspar", environment="staging",
                                         log_root=tmp))
        # semconv/ is a Weaver registry, not pond apply input.
        configs = [p for p in sorted(CONFIG.rglob("*.yaml")) if CONFIG / "semconv" not in p.parents]
        for path in [*configs, analytics]:
            check_resources(pond, path, stop, env)

        sites = {"caspar": (CONFIG / "site.yaml", ROOT / "site", "."),
                 "noyo": (CONFIG / "noyo.yaml", CONFIG / "noyo/site", "system/site"),
                 "selfmon": (CONFIG / "watershop-selfmon.yaml", CONFIG / "selfmon/site", "system/site"),
                 "analytics": (analytics, CONFIG / "analytics/site", "analytics/templates")}
        for name, (path, sources, mount) in sites.items():
            site, = (doc["spec"]["config"] for doc in yaml.safe_load_all(path.read_text())
                     if doc and doc.get("spec", {}).get("factory") == "sitegen")
            render(pond, work, name, site, sources, mount, env)
        # The retained standalone septic pages no longer have a dedicated site config.
        render(pond, work, "septic", {"site": {"title": "Septic"}}, CONFIG / "septic/site", ".", env)


if __name__ == "__main__":
    main()
