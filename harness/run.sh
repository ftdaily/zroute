#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
python3 "$SCRIPT_DIR/replay.py" "$@"
python3 "$SCRIPT_DIR/e2e_phase3.py"
(cd "$SCRIPT_DIR/../gateway" && go test -timeout 60s ./internal/translator/... ./internal/compression/...)
