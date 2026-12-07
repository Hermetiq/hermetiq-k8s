#!/usr/bin/env bash
# BigQuery analytics must leave PostgreSQL partition maintenance unchanged,
# apart from the CDC guard on the main maintenance CronJob.
# Requires helm and Python's PyYAML package.
set -euo pipefail
test_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
python3 "${test_dir}/olap_maintenance_isolation.py"
