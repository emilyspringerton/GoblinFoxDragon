#!/usr/bin/env bash
# Builds the GFD MUD server the training league runs (../build/gfd-mud): the same apps2/mud binary as the live server.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p build
GOWORK=off go build -o build/gfd-mud ./apps2/mud
echo "built build/gfd-mud"
