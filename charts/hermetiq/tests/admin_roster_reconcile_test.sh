#!/usr/bin/env bash
set -euo pipefail
test_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
python3 -B "$test_dir/admin_roster_reconcile_test.py"
