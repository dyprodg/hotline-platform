#!/usr/bin/env bash
# Removes the hotline cluster and everything in it. Touches nothing else.
set -euo pipefail
export PATH="$HOME/.local/bin:$PATH"
k3d cluster delete hotline
echo "Removed. Also remove the hotline site block from the reverse proxy if you added one."
