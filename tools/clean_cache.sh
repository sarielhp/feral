#!/usr/bin/env bash
set -euo pipefail

# Ensure we are in the repository root
cd "$(dirname "$0")/.."

# Check if feral binary exists, compile if missing
if [ ! -x "./bin/feral" ]; then
    make
fi

echo "Cleaning local email cache using built-in cache command..."
exec ./bin/feral utils cache prune --wipe
