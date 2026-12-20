#!/bin/sh
# Builds the Box's parts from Bruno's open-source code and compiles them to QuickJS bytecode.
#   js/build.sh <bruno checkout> [git ref, default oss/main]
# Run it again whenever Bruno changes or modernc.org/quickjs is upgraded: bytecode does not load across
# QuickJS releases.
set -eu
BRUNO=$(cd "$1" && pwd)
REF=${2:-oss/main}
HERE=$(cd "$(dirname "$0")" && pwd)
OUT=$HERE/../internal/box/parts
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

git -C "$BRUNO" archive "$REF" packages/bruno-js/src packages/bruno-common/src packages/bruno-query/src | tar -x -C "$TMP"
ln -s "$BRUNO/node_modules" "$TMP/node_modules"
# Bruno's assertion runtime imports its own QuickJS sandbox, which needs Node. gru runs that runtime's plain
# JavaScript path inside its own engine, so the import is replaced by a stub that fails by name if reached.
cp "$HERE/shims/unavailable.js" "$TMP/packages/bruno-js/src/sandbox/quickjs/index.js"
# The entry files are bundled from inside the temporary tree so that their imports resolve against Bruno's
# installed modules.
cp -R "$HERE" "$TMP/gru-js"
HERE_IN=$TMP/gru-js
mkdir -p "$OUT" "$TMP/out"
git -C "$BRUNO" rev-parse "$REF" > "$OUT/BRUNO_COMMIT"

bundle() {
  part=$1
  shift
  "$BRUNO/node_modules/.bin/esbuild" "$HERE_IN/$part.js" --bundle --minify --format=iife --platform=browser --target=es2022 \
    --outfile="$TMP/out/$part.js" --log-level=error \
    --alias:bruno-js="$TMP/packages/bruno-js/src" \
    --alias:bruno-common="$TMP/packages/bruno-common/src" \
    --alias:@usebruno/query="$TMP/packages/bruno-query/src/index.ts" \
    --alias:@usebruno/common="$HERE_IN/shims/common.js" \
    --alias:@usebruno/requests="$HERE_IN/shims/requests.js" \
    --alias:quickjs-emscripten="$HERE_IN/shims/unavailable.js" \
    --alias:handlebars="$HERE_IN/shims/unavailable.js" \
    --alias:fs="$HERE_IN/shims/unavailable.js" --alias:path="$HERE_IN/shims/unavailable.js" \
    --alias:node:crypto="$HERE_IN/shims/unavailable.js" --alias:crypto="$HERE_IN/shims/unavailable.js" \
    "$@"
}
bundle bruno --alias:@faker-js/faker="$HERE_IN/shims/faker.js"
# The faker that Bruno's own table of generators is written for is the one bruno-common depends on. The copy
# at the top of node_modules can be an older one with different names.
bundle dynamic --alias:faker-en="$BRUNO/packages/bruno-common/node_modules/@faker-js/faker/dist/locale/en.js"
node -e "const g=require('$BRUNO/packages/bruno-js/src/sandbox/bundle-browser-rollup.js');require('fs').writeFileSync('$TMP/out/libs.js','('+g.toString()+')()')"

cd "$HERE/.."
for part in bruno dynamic libs; do
  go run ./js/compile "$TMP/out/$part.js" "$OUT/$part.bc"
done
