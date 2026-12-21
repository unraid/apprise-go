#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."

python3 -m venv .venv
. .venv/bin/activate

source_root="${APPRISE_SOURCE_ROOT:-../apprise}"
upstream_version="$(sed -n 's/^var UpstreamVersion = "\([^"]*\)"$/\1/p' internal/version/version.go)"
if [[ -z "$upstream_version" ]]; then
  echo "Missing UpstreamVersion in internal/version/version.go" >&2
  exit 1
fi

python -m pip install --upgrade pip
if [[ -f "$source_root/pyproject.toml" ]]; then
  python -m pip install -e "${source_root}[all-plugins]"
elif [[ -n "${APPRISE_SOURCE_ROOT:-}" ]]; then
  echo "APPRISE_SOURCE_ROOT must point to an Apprise source checkout" >&2
  exit 1
else
  python -m pip install "apprise[all-plugins]==$upstream_version"
fi

python - "$upstream_version" <<'PYTHON'
import sys

import apprise

if apprise.__version__ != sys.argv[1]:
    raise SystemExit(f"Expected Apprise {sys.argv[1]}, found {apprise.__version__}")
PYTHON

# AMQP 1.0 is intentionally excluded from upstream's all-plugins extra.
# Its real broker parity cases require the source-built Proton adapter.
python -m pip install "python-qpid-proton==0.40.0"
python -c 'import pika, proton'
