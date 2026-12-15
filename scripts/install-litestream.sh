#!/usr/bin/env bash
# Install one fixed Litestream (Linux, x86_64) into a folder: the one given, or
# on a GitHub runner its own temporary one, which is put on the PATH of the
# steps that follow. The program is given the key that reads every backup, so
# the archive must match the checksum below before anything in it is used.
#
# To upgrade: change both values, and run tests/restore_check_test.sh, because
# the restore check relies on what this version prints. Keep the version the
# same as or newer than the one in the apps' Dockerfiles. The checksum is in
# checksums.txt at https://github.com/benbjohnson/litestream/releases
set -euo pipefail

version=0.5.21
sha256=c6bf22d41d4d33a1b7bdcab72babba74f412d20b3404ac4079dd32902c914cb6

dir="${1:-${RUNNER_TEMP:?}/litestream}"
archive="$dir/litestream.tar.gz"
mkdir -p "$dir"
curl --fail --silent --show-error --location --retry 3 --output "$archive" \
	"https://github.com/benbjohnson/litestream/releases/download/v$version/litestream-$version-linux-x86_64.tar.gz"
echo "$sha256  $archive" | sha256sum --check -
tar -xzf "$archive" -C "$dir" litestream
rm "$archive"
if [ $# -eq 0 ]; then
	echo "$dir" >>"${GITHUB_PATH:?}"
fi
"$dir/litestream" version
