#!/usr/bin/env bash
# web/static/vendor/qr-decode.min.js를 다시 만든다. Node.js와 npm이 필요하고 npm 레지스트리에서 받는다.
set -euo pipefail
dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$dir"
npm ci --ignore-scripts
out="$dir/../../web/static/vendor/qr-decode.min.js"
meta="$(mktemp)"
./node_modules/.bin/esbuild entry.js \
  --bundle --minify --format=iife --platform=browser --target=es2018 \
  --legal-comments=none \
  --inject:buffer-shim.js \
  --define:process.env.NODE_ENV=\"production\" \
  --metafile="$meta" \
  --outfile="$out"
node add-notices.mjs "$meta" "$out"
rm -f "$meta"
