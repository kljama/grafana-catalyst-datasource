#!/usr/bin/env bash
# Local test package. Published releases are built only by .github/workflows/release.yml.
set -euo pipefail

PLUGIN_ID="grafana-catalyst-datasource"

# One version for the zip and plugin.json: the tag of this exact commit, else a dev version.
# "git describe --abbrev=0" named untagged code after the last release.
if [ -z "$(git status --porcelain)" ] && TAG=$(git describe --tags --exact-match --match 'v*' 2>/dev/null); then
  PLUGIN_VERSION="${TAG#v}"
else
  PLUGIN_VERSION="0.0.0-dev.g$(git rev-parse --short HEAD)"
fi
ZIPNAME="${PLUGIN_ID}-${PLUGIN_VERSION}.zip"
STAGE=$(mktemp -d)
cp package.json package-lock.json "$STAGE/"
restore() {
  cp "$STAGE/package.json" "$STAGE/package-lock.json" .
  rm -rf "$STAGE"
}
trap restore EXIT

echo "==> Building ${PLUGIN_ID} v${PLUGIN_VERSION}"
rm -rf dist "${ZIPNAME}"
npm version --no-git-tag-version --allow-same-version "${PLUGIN_VERSION}" >/dev/null
npm run build
go run github.com/magefile/mage -v BuildAll

mkdir "$STAGE/zip"
cp -R dist "$STAGE/zip/${PLUGIN_ID}"
# Fixed modes, as in release.yml: the umask of the build must not end up in the zip.
find "$STAGE/zip/${PLUGIN_ID}" -type d -exec chmod 755 {} +
find "$STAGE/zip/${PLUGIN_ID}" -type f -exec chmod 644 {} +
chmod 755 "$STAGE/zip/${PLUGIN_ID}/${PLUGIN_ID}_"*
(cd "$STAGE/zip" && zip -q -r -X "$OLDPWD/${ZIPNAME}" "${PLUGIN_ID}")
sha256sum "${ZIPNAME}"
