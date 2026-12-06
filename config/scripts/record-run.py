#!/usr/bin/env python3
"""Publish the systemd outcome separately from the pond's sensor evidence."""

from datetime import datetime, timezone
import json
import os
from pathlib import Path
import sys
import tempfile


def record(directory):
    result = os.environ["SERVICE_RESULT"]
    code = os.environ.get("EXIT_CODE")
    status = os.environ.get("EXIT_STATUS")
    report = {
        "completed_at": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        "state": "healthy" if (result, code, status) == ("success", "exited", "0") else "alarm",
        "result": result,
        "exit_code": code,
        "exit_status": status,
    }
    out = tempfile.NamedTemporaryFile(mode="w", dir=directory, delete=False)
    path = Path(out.name)
    try:
        with out:
            json.dump(report, out)
            out.write("\n")
            os.fchmod(out.fileno(), 0o644)
        path.replace(directory / "run.json")
    finally:
        path.unlink(missing_ok=True)


if __name__ == "__main__":
    record(Path(sys.argv[1]))
