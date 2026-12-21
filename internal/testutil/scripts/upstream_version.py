"""Validate that generators use the Go port's pinned Apprise version."""
import re
from pathlib import Path


def require_pinned_apprise(installed_version):
    version_file = Path(__file__).resolve().parents[2] / "version" / "version.go"
    match = re.search(r'^var UpstreamVersion = "([^"]+)"$', version_file.read_text(), re.MULTILINE)
    if match is None:
        raise SystemExit(f"UpstreamVersion missing from {version_file}")
    expected_version = match.group(1)
    if installed_version != expected_version:
        raise SystemExit(f"Expected Apprise {expected_version}, found {installed_version}")
