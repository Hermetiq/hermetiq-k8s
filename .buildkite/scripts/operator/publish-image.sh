#!/usr/bin/env bash
set -euo pipefail
source .buildkite/scripts/operator/common.sh

prepare_operator main
login_publisher
build_operator "$(git rev-parse --short HEAD)"
