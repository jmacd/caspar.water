"""Wait once per boot for staging producers before starting the site pull."""

from datetime import datetime
import json
from pathlib import Path
import subprocess
import sys
import time


def water_ready(report, boot, now):
    for check in report["checks"]:
        freshness = check.get("evidence", {}).get("freshness")
        if not freshness or freshness["column"] != "well_depth_value":
            continue
        latest = freshness.get("latest")
        if latest:
            sample = datetime.fromisoformat(latest["timestamp"].replace("Z", "+00:00"))
            return boot <= sample.timestamp() <= now
    return False


def pending(boot):
    waiting = []
    try:
        report = json.loads(Path("/var/www/monitor/water-staging/status.json").read_text())
        if not water_ready(report, boot, time.time()):
            waiting.append("post-boot well-depth sample")
    except FileNotFoundError:
        waiting.append("water-staging status.json")

    # The monitor can see a commit before its auto-push finishes. Check the
    # oneshots *after* reading the sample. Monotonic exit times reset at boot.
    for pond in ("water", "septic", "noyo"):
        unit = f"pond@{pond}-staging.service"
        output = subprocess.check_output(
            ["systemctl", "--user", "show", unit, "-p", "ActiveState",
             "-p", "Result", "-p", "ExecMainExitTimestampMonotonic"],
            text=True, timeout=5,
        )
        fields = dict(line.split("=", 1) for line in output.splitlines())
        if (fields["ActiveState"] != "inactive" or fields["Result"] != "success"
                or not int(fields["ExecMainExitTimestampMonotonic"])):
            waiting.append(f"{unit} ({fields['ActiveState']}, {fields['Result']})")
    return waiting


def wait_for_producers(boot):
    deadline = time.monotonic() + 15 * 60
    previous = None
    while True:
        try:
            reasons = pending(boot)
        except (OSError, subprocess.SubprocessError, ValueError, KeyError, TypeError) as error:
            reasons = [f"readiness check failed: {error}"]
        if not reasons:
            print("Staging producers ready for site pull", flush=True)
            return
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            print("WARNING: building after 15 minutes still waiting for " + ", ".join(reasons),
                  file=sys.stderr)
            return
        if reasons != previous:
            print("Waiting for " + ", ".join(reasons), flush=True)
            previous = reasons
        time.sleep(min(10, remaining))


if __name__ == "__main__":
    marker = Path(sys.argv[1]) / "pond-site-staging-startup"
    if not marker.exists():
        wait_for_producers(time.time() - time.clock_gettime(time.CLOCK_BOOTTIME))
        marker.touch()
