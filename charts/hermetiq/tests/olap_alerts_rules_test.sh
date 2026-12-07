#!/usr/bin/env bash
# Evaluate the rendered BigQuery publication alerts against sample series.
# Requires helm, promtool and Python's PyYAML package.
set -euo pipefail
test_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
command -v promtool >/dev/null || { echo 'promtool is required for the BigQuery publication alert tests' >&2; exit 1; }
python3 "${test_dir}/olap_alerts_rules.py"
