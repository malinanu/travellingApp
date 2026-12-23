#!/usr/bin/env bash
# Copies the taxonomy (server/internal/taxonomy/taxonomy.json, the single
# source of truth for tag, occasion, time block and area IDs) to the app
# and web copies. Run it after editing the server file, then commit all
# three. `go test ./internal/taxonomy/` fails while the copies differ.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
src="$root/server/internal/taxonomy/taxonomy.json"

if command -v python3 >/dev/null 2>&1; then
  python3 -c 'import json,sys; json.load(open(sys.argv[1], encoding="utf-8"))' "$src" \
    || { echo "sync-taxonomy: $src is not valid JSON" >&2; exit 1; }
fi

for dest in "$root/app/assets/taxonomy/taxonomy.json" "$root/web/packages/shared/src/taxonomy.json"; do
  mkdir -p "$(dirname "$dest")"
  cp "$src" "$dest"
  echo "synced ${dest#"$root"/}"
done
