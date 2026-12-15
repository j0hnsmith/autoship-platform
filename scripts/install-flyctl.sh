#!/usr/bin/env bash
# Install one fixed flyctl on a GitHub runner (Linux, x86_64) and put it on the
# PATH of the steps that follow. The program is given the app's deploy token, so
# the archive must match the checksum below before anything in it is used.
#
# To upgrade: change both values. The checksum is in the release's
# flyctl_<version>_checksums.txt at https://github.com/superfly/flyctl/releases
set -euo pipefail

version=0.5.35
sha256=7827114d49d24f76ddc1c2cfd41cf84e93c2a3e3c74607aea171efd9cd364992

dir="${RUNNER_TEMP:?}/flyctl"
archive="$dir/flyctl.tar.gz"
mkdir -p "$dir"
curl --fail --silent --show-error --location --retry 3 --output "$archive" \
	"https://github.com/superfly/flyctl/releases/download/v$version/flyctl_${version}_Linux_x86_64.tar.gz"
echo "$sha256  $archive" | sha256sum --check -
tar -xzf "$archive" -C "$dir" flyctl
rm "$archive"
ln -sf flyctl "$dir/fly"
echo "$dir" >>"${GITHUB_PATH:?}"
"$dir/fly" version
