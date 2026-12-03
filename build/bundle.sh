#!/usr/bin/env bash
# Packs one release bundle of the plugin.
#
#   build/bundle.sh <mm12|mm11> [version]
#
# Expects the server binaries in server/dist/ and the webapp built for the target in
# webapp/dist-<target>/main.js. Writes dist/<plugin id>-<version>-<target>.tar.gz.
set -euo pipefail

target="${1:?usage: build/bundle.sh <mm12|mm11> [version]}"
case "$target" in
  mm12) min_server_version="12.0.0" ;;
  mm11) min_server_version="11.0.0" ;;
  *) echo "unknown target: $target (expected mm12 or mm11)" >&2; exit 1 ;;
esac

cd "$(dirname "$0")/.."
plugin_id="$(node -p "require('./plugin.json').id")"
version="${2:-$(node -p "require('./plugin.json').version")}"
version="${version#v}"

webapp_bundle="webapp/dist-$target/main.js"
[ -f "$webapp_bundle" ] || { echo "missing $webapp_bundle" >&2; exit 1; }

stage="dist/$target/$plugin_id"
rm -rf "dist/$target"
mkdir -p "$stage/server/dist" "$stage/webapp/dist"

# The manifest of the bundle: the version being released and the target's minimum server.
node -e '
  const fs = require("fs");
  const [out, version, minServer] = process.argv.slice(1);
  const manifest = JSON.parse(fs.readFileSync("plugin.json", "utf8"));
  manifest.version = version;
  manifest.min_server_version = minServer;
  fs.writeFileSync(out, JSON.stringify(manifest, null, 4) + "\n");
' "$stage/plugin.json" "$version" "$min_server_version"

for exe in $(node -p "Object.values(require('./plugin.json').server.executables).join(' ')"); do
  [ -f "$exe" ] || { echo "missing server binary $exe" >&2; exit 1; }
  cp "$exe" "$stage/$exe"
done
cp "$webapp_bundle" "$stage/webapp/dist/main.js"
cp -r assets public "$stage/"
cp LICENSE LICENSE-APACHE-2.0 NOTICE "$stage/"

archive="dist/$plugin_id-$version-$target.tar.gz"
tar -C "dist/$target" -czf "$archive" "$plugin_id"
echo "$archive"
