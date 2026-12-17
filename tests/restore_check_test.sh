#!/usr/bin/env bash
# The round trip of the nightly restore check: make real backups with
# Litestream in a local S3 store (MinIO), spoil some of them, and see that
# autoship-restore-check passes the good ones and fails the others, each for
# the right reason.
#
#   tests/restore_check_test.sh                  MinIO in a container (podman or docker)
#   tests/restore_check_test.sh --plain          MinIO as a plain program
#   tests/restore_check_test.sh --tools <dir>    keep the two downloads in <dir> for the next run
#
# Needs Linux on x86_64, go, python3, curl 7.75 or newer, and the network for
# the downloads. Every key in it is made up. It removes all it made when it
# ends, and what a killed run left when it starts.
set -euo pipefail
cd "$(dirname "$0")/.."

# MinIO's images can no longer be pulled, and this is the last release on
# GitHub that has a program to download. It serves only this test.
minio_release=RELEASE.2025-09-07T16-13-09Z
minio_sha256=7c5bd8512c6e966455b1d198209358b2d191c77a83ab377c4073281065fb855f
image=docker.io/library/alpine@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2 # 3.23

form=container
tools=
while [ $# -gt 0 ]; do
	case $1 in
	--plain) form=plain ;;
	--tools) tools=$(mkdir -p "${2:?}" && cd "$2" && pwd) && shift ;;
	*) sed -n '2,15s/^# \{0,1\}//p' "$0" >&2 && exit 2 ;;
	esac
	shift
done

# Nothing from the environment may reach the test: no key, and not GitHub's
# output format.
for v in $(compgen -e); do
	case $v in AWS_* | LITESTREAM_* | MINIO_* | BACKUP_READ_* | GITHUB_*) unset "$v" ;; esac
done

# --- What this test makes, and how it goes away ----------------------------

name=autoship-test-restore-check # the container, and the folder
work=${TMPDIR:-/tmp}/$name-$(id -u)

engine=
if [ "$form" = container ]; then
	engine=$(command -v podman || command -v docker) || {
		echo "neither podman nor docker is here; try --plain" >&2
		exit 1
	}
fi

# The folder is also the lock, so that two runs do not remove each other's work.
mkdir -p -m 700 "$work"
exec 9<"$work"
if ! flock -w 10 9 || ! [ "$work" -ef /dev/fd/9 ]; then
	echo "another run of this test is using $work" >&2
	exit 1
fi

remove_all() {
	# Both programs have the folder in their arguments, and nothing else does.
	{ pkill -KILL -u "$(id -u)" -f -- "$work/" && wait; } 2>/dev/null || true
	if [ -n "$engine" ]; then
		"$engine" rm -f "$name" >/dev/null 2>&1 || true
		if [ -e "$work/pulled-image" ]; then
			"$engine" rmi "$image" >/dev/null 2>&1 || true
		fi
	fi
	find "$work" -mindepth 1 -delete
}
finish() {
	status=$?
	trap - EXIT
	if [ "$status" -ne 0 ] && [ -e "$work/minio.log" ]; then
		echo "--- MinIO's log:" >&2
		tail -n 20 "$work/minio.log" >&2
	fi
	remove_all
	rmdir "$work"
	exit "$status"
}
remove_all
trap finish EXIT
trap 'exit 130' INT TERM HUP

mkdir "$work/tmp" "$work/db" "$work/objects"
export TMPDIR="$work/tmp"

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

# --- Programs ---------------------------------------------------------------

[ -n "$tools" ] || { tools="$work/tools" && mkdir "$tools"; }
minio="$tools/minio.$minio_release"
if ! echo "$minio_sha256  $minio" | sha256sum --check --status - 2>/dev/null; then
	curl --fail --silent --show-error --location --retry 3 --output "$minio" \
		"https://github.com/minio/minio/releases/download/$minio_release/minio.linux-amd64.$minio_release"
	echo "$minio_sha256  $minio" | sha256sum --check --status - || fail "MinIO's checksum is wrong"
	chmod 755 "$minio"
fi
scripts/install-litestream.sh "$tools" >/dev/null
litestream="$tools/litestream"
go build -o "$work/check" ./cmd/autoship-restore-check

# --- The S3 store -----------------------------------------------------------

key=made-up-$RANDOM$RANDOM
secret=made-up-$RANDOM$RANDOM$RANDOM$RANDOM
export MINIO_ROOT_USER=$key MINIO_ROOT_PASSWORD=$secret MINIO_BROWSER=off MINIO_UPDATE=off

s3() { # s3 <path> [curl arguments]: one signed request
	local path=$1
	shift
	curl --fail --silent --show-error --max-time 20 --aws-sigv4 aws:amz:us-east-1:s3 \
		--user "$key:$secret" "$@" "$endpoint/$path"
}

start_store() {
	local port
	for port in $(seq 20120 20199); do
		# Skip a port that something else already answers on.
		if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then continue; fi
		endpoint=http://127.0.0.1:$port
		if [ "$form" = plain ]; then
			"$minio" server --quiet --address "127.0.0.1:$port" "$work/data" >"$work/minio.log" 2>&1 9<&- &
		else
			"$engine" image inspect "$image" >/dev/null 2>&1 || touch "$work/pulled-image"
			"$engine" run --detach --rm --name "$name" --publish "127.0.0.1:$port:9000" \
				--volume "$minio:/minio:ro" \
				--env MINIO_ROOT_USER --env MINIO_ROOT_PASSWORD --env MINIO_BROWSER --env MINIO_UPDATE \
				"$image" /minio server --quiet --address :9000 /data >"$work/minio.log" 2>&1 9<&-
		fi
		# Only our own server knows this run's random key.
		for _ in $(seq 60); do
			if s3 "" >/dev/null 2>&1; then return; fi
			sleep 0.5
		done
		fail "MinIO did not start on port $port"
	done
	fail "no free port from 20120 to 20199"
}
start_store

# --- Backups ----------------------------------------------------------------

replica() { echo "s3://$1/db?endpoint=$endpoint&region=auto"; }
export LITESTREAM_ACCESS_KEY_ID=$key LITESTREAM_SECRET_ACCESS_KEY=$secret

# sql <database> <statements>
sql() {
	python3 -I -c 'import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript(sys.argv[2])
c.close()' "$work/db/$1" "$2"
}

# replicate <database> <bucket>: the template's litestream.yml, only faster.
replicate() {
	cat >"$work/$2.yml" <<YML
snapshot:
  interval: 10s
  retention: 720h
levels:
  - interval: 3s
dbs:
  - path: $work/db/$1
    replica:
      url: s3://$2/db
      region: auto
      endpoint: $endpoint
      sync-interval: 1s
      l0-retention: 720h
YML
	"$litestream" replicate -config "$work/$2.yml" >"$work/$2.log" 2>&1 9<&- &
	replicating=$!
}

# files <bucket>: level, first and last transaction and upload time of each file
files() {
	"$litestream" ltx -level all -json "$(replica "$1")" | python3 -I -c 'import datetime, json, sys
for f in json.load(sys.stdin):
    at = datetime.datetime.fromisoformat(f["timestamp"].replace("Z", "+00:00"))
    print(f["level"], f["min_txid"], f["max_txid"], int(at.timestamp()))'
}

wait_for() { # wait_for <what> <command...>: for at most 40 seconds
	local what=$1
	shift
	for _ in $(seq 80); do
		if "$@"; then return; fi
		sleep 0.5
	done
	fail "waited too long for $what"
}

for bucket in good old unreadable corrupt empty last; do
	s3 "$bucket-backup" --request PUT >/dev/null
done

# The good one: a change, then nothing but Litestream's own snapshot of it.
# Snapshots come at :00, :10 and so on, so the change is made well before one.
sql good.db 'PRAGMA journal_mode=WAL;
	CREATE TABLE secret_patients (id INTEGER PRIMARY KEY, name TEXT);
	CREATE INDEX secret_patients_name ON secret_patients (name);
	WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3000)
	INSERT INTO secret_patients (name) SELECT printf("name %08d", i) FROM n;'
replicate good.db good-backup
has_files() { [ -n "$(files "$1" 2>/dev/null)" ]; }
wait_for "the first backup" has_files good-backup
while [ $((10#$(date +%s) % 10)) -ne 1 ]; do sleep 0.2; done
sql good.db 'INSERT INTO secret_patients (name) VALUES ("the newest change");'
changed=$(date +%s)
# A snapshot (level 9) that ends at the newest transaction, uploaded later.
late_snapshot() {
	files good-backup | awk -v changed="$changed" '
		$3 > top { top = $3; late = 0 }
		$3 == top && $1 == 9 && $4 >= changed + 5 { late = 1 }
		END { exit !(late && top > "0000000000000001") }'
}
wait_for "a snapshot of the newest change" late_snapshot
kill "$replicating"
wait "$replicating" || true

# The same files again in other buckets, spoiled where the case needs it.
files good-backup | while read -r level min max _; do
	path=$(printf 'db/%04x/%s-%s.ltx' "$level" "$min" "$max")
	s3 "good-backup/$path" --output "$work/objects/whole"
	s3 "old-backup/$path" --upload-file "$work/objects/whole" >/dev/null
	s3 "last-backup/$path" --upload-file "$work/objects/whole" >/dev/null
	# Its first 100 bytes stay good, so only reading the data can tell.
	{
		head -c 100 "$work/objects/whole"
		tail -c +101 "$work/objects/whole" | tr '\000-\377' '\001-\377\000'
	} >"$work/objects/spoiled"
	s3 "unreadable-backup/$path" --upload-file "$work/objects/spoiled" >/dev/null
done

# A database that was already damaged when Litestream copied it: one entry of
# its index differs from the table.
python3 -I - "$work/db/good.db" "$work/db/corrupt.db" <<'PY'
import sqlite3, sys
src, dst = sys.argv[1:]
a, b = sqlite3.connect(src), sqlite3.connect(dst)
a.backup(b)
b.execute("PRAGMA journal_mode=DELETE")
root = b.execute("SELECT rootpage FROM sqlite_master WHERE name='secret_patients_name'").fetchone()[0]
size = b.execute("PRAGMA page_size").fetchone()[0]
a.close()
b.close()
data = bytearray(open(dst, "rb").read())
# The index's pages are type 2 (inside) and 10 (leaf).
for page in range(root, len(data) // size):
    start = page * size
    if data[start] == 10:
        at = data.find(b"name 0000", start, start + size)
        if at >= 0:
            data[at:at + 4] = b"NAME"
            break
else:
    sys.exit("no index page was found to damage")
open(dst, "wb").write(data)
PY
replicate corrupt.db corrupt-backup
wait_for "the corrupt database's backup" has_files corrupt-backup
kill "$replicating"
wait "$replicating" || true

# --- The check --------------------------------------------------------------

unset LITESTREAM_ACCESS_KEY_ID LITESTREAM_SECRET_ACCESS_KEY MINIO_ROOT_USER MINIO_ROOT_PASSWORD

# registry <name:bucket:limit>...: an empty limit is no limit
registry() {
	local app bucket limit
	echo 'namespaces:
  personal:
    github: {owner: j0hnsmith, id: 118963}
    fly_org: TODO
    cloudflare: {account_id: TODO, access_team_domain: TODO, zones: TODO}
    apps:'
	for app; do
		IFS=: read -r app bucket limit <<<"$app"
		echo "      - {name: $app, github_repo: {name: TODO, id: TODO}, fly_app: TODO, backup_bucket: $bucket,"
		echo "         ${limit:+backup_max_age: $limit, }domain: TODO, access: TODO, status: active}"
	done
	echo '  batterysense:
    github: {owner: BatterySense, id: 369459078}
    fly_org: TODO
    cloudflare: {account_id: TODO, access_team_domain: TODO, zones: TODO}
    apps: []'
}

# Every fly_app here is blank, so no app is woken. The wake address and the wait
# are only for a mistake in this test: it must not reach a real app or wait.
# check <wanted exit status> <secret key> <app>...: prints to $work/out
check() {
	local want=$1 with=$2 got=0
	shift 2
	registry "$@" >"$work/namespaces.yaml"
	BACKUP_READ_ACCESS_KEY_ID=$key BACKUP_READ_SECRET_ACCESS_KEY=$with \
		"$work/check" -endpoint "$endpoint" -litestream "$litestream" -timeout 60s \
		-wake-address http://127.0.0.1:9 -wait 0s "$work/namespaces.yaml" \
		>"$work/out" 2>&1 || got=$?
	sed 's/^/    /' "$work/out"
	[ "$got" -eq "$want" ] || fail "exit status $got, want $want"
	if grep -qF -e "$secret" -e "$with" -e secret_patients -e 'name 0' "$work/out"; then
		fail "the output holds a key or something from a database"
	fi
	[ -z "$(ls -A "$work/tmp")" ] || fail "a restored copy was left behind"
}
says() { grep -qE -- "$1" "$work/out" || fail "the output does not say: $1"; }

contents() {
	local bucket
	for bucket in good old unreadable corrupt empty last; do
		s3 "$bucket-backup?list-type=2" | grep -oE '<(Key|LastModified|ETag|Size)>[^<]*' || true
	done
}
contents >"$work/before"

echo "a good backup passes and its age is reported"
check 0 "$secret" good:good-backup:1h
says '^warning: not woken: personal/good: its fly_app is still blank'
says '^ok: personal/good: bucket good-backup: restored, integrity_check ok; its newest change is [0-9a-z]+ old \([^)]+\); backup_max_age is 1h0m0s$'
says '^backups checked: 1, of which good: 1, failed: 0; apps skipped for a blank: 0$'
reported=$(date -d "$(sed -nE 's/^ok: .* old \(([^)]+)\).*/\1/p' "$work/out")" +%s)
if [ $((reported - changed)) -lt -2 ] || [ $((reported - changed)) -gt 4 ]; then
	fail "the reported time is $((reported - changed)) seconds after the newest change"
fi

echo "each bad backup fails, for its own reason, and hides nothing after it"
check 1 "$secret" blank:TODO: unreadable:unreadable-backup: corrupt:corrupt-backup: old:old-backup:1s \
	empty:empty-backup: none:no-such-bucket: last:last-backup:
says '^warning: skipped: personal/blank: its backup is NOT checked'
says '^error: FAILED: personal/unreadable: bucket unreadable-backup: the restore failed: '
says '^error: FAILED: personal/corrupt: bucket corrupt-backup: the backup was restored, but the database in it is corrupt'
says '^error: FAILED: personal/old: bucket old-backup: the backup is too old: .* backup_max_age is 1s$'
says '^error: FAILED: personal/empty: bucket empty-backup: there is no backup in the bucket'
says '^error: FAILED: personal/none: bucket no-such-bucket: the bucket cannot be listed: .*NoSuchBucket'
says '^ok: personal/last: bucket last-backup: restored, integrity_check ok; .*; no backup_max_age set$'
says '^backups checked: 6, of which good: 1, failed: 5; apps skipped for a blank: 1$'

echo "a blank beside a good backup only warns"
check 0 "$secret" blank:TODO: good:good-backup:
says '^warning: skipped: personal/blank: '

echo "nothing but blanks is not a pass"
check 1 "$secret" blank:TODO:
says '^error: NOTHING WAS CHECKED'

echo "a wrong key fails"
check 1 made-up-but-wrong good:good-backup:
says '^error: FAILED: personal/good: bucket good-backup: the bucket cannot be listed: .*SignatureDoesNotMatch'

echo "the check changed nothing in the buckets"
contents >"$work/after"
[ -s "$work/before" ] || fail "the buckets could not be listed"
cmp "$work/before" "$work/after" || fail "a bucket was changed"

echo "RESTORE-CHECK-TEST-OK ($form)"
