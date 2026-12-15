#!/usr/bin/env bash
# Tests the rules of the shared deploy workflow. It takes the deploy.sh lines
# out of .github/workflows/deploy.yml and runs them as they stand, in a folder
# laid out like the runner's, with stand-ins for fly and the network:
#
#   fly   a script that records how it was called, one file per command
#   curl  the real curl, sent to a small local server instead of fly.dev
#
# Needs bash, git, curl and python3. Prints DEPLOY-RULES-OK when all rules hold.
set -euo pipefail

repo="$(cd "$(dirname "$0")/.." && pwd)"
workflow="$repo/.github/workflows/deploy.yml"
tmp="${TMPDIR:-/tmp}"

# A killed run cannot clean up after itself, so the next one does.
find "$tmp" -maxdepth 1 -name 'autoship-deploy-test.*' -user "$(id -u)" -mmin +60 -exec rm -rf {} + 2>/dev/null || true
work="$(mktemp -d "$tmp/autoship-deploy-test.XXXXXX")"
server=
cleanup() {
	if [[ -n "$server" ]]; then kill "$server" 2>/dev/null && wait "$server" 2>/dev/null; fi
	rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

failures=0
ok() { echo "ok    $1"; }
bad() {
	echo "FAIL  $1"
	if [[ -s "$work/log" ]]; then sed 's/^/        /' "$work/log"; fi
	failures=$((failures + 1))
}
# check <what must hold> <command...>
check() {
	local what="$1"
	shift
	if "$@"; then ok "$what"; else bad "$what"; fi
}

# --- The runner's folder ------------------------------------------------------

mkdir "$work/bin" "$work/app"
ln -s "$repo" "$work/platform"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
git -C "$work/app" init -q -b main
git -C "$work/app" -c user.name=test -c user.email=test@example.invalid commit -q --allow-empty -m first
commit="$(git -C "$work/app" rev-parse --short HEAD)"

cat >"$work/bin/fly" <<'EOF'
#!/usr/bin/env bash
case "$1" in
config) call=fly-config ;;
*) call=fly-call ;;
esac
{ pwd -P; printf '%s\n' "$@"; } >"$WORK/$call"
if [[ "$call" == fly-call && ! -e "$WORK/fly-config" ]]; then : >"$WORK/fly-unchecked"; fi
exit "$(cat "$WORK/$call-exit")"
EOF

# Only the address changes, so curl's own handling of errors is what is tested.
cat >"$work/bin/curl" <<'EOF'
#!/usr/bin/env bash
args=()
for arg in "$@"; do
	case "$arg" in
	https://demo-app.fly.dev/*) arg="http://127.0.0.1:$(cat "$WORK/port")/${arg#https://*/}" ;;
	http*) echo "curl stand-in: unexpected address $arg" >&2; exit 99 ;;
	esac
	args+=("$arg")
done
exec "$REAL_CURL" --noproxy '*' "${args[@]}"
EOF
chmod +x "$work/bin/fly" "$work/bin/curl"

# Answers /healthz with the first line of the file "answers" ("<status> <body>")
# and drops that line unless it is the last one.
cat >"$work/server.py" <<'EOF'
import http.server, os, sys
work = sys.argv[1]
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        path = os.path.join(work, "answers")
        with open(path) as f:
            lines = f.read().splitlines()
        if len(lines) > 1:
            with open(path, "w") as f:
                f.write("\n".join(lines[1:]) + "\n")
        status, body = lines[0].split(" ", 1)
        if self.path != "/healthz":
            status, body = "404", "not found"
        self.send_response(int(status))
        self.end_headers()
        self.wfile.write((body + "\n").encode())
    def log_message(self, *args):
        pass
for port in range(20100, 20200):
    try:
        httpd = http.server.HTTPServer(("127.0.0.1", port), Handler)
        break
    except OSError:
        continue
else:
    sys.exit("no free port from 20100 to 20199")
with open(os.path.join(work, "port.new"), "w") as f:
    f.write(str(port))
os.rename(os.path.join(work, "port.new"), os.path.join(work, "port"))
httpd.serve_forever()
EOF
REAL_CURL="$(command -v curl)"
export WORK="$work" REAL_CURL
python3 "$work/server.py" "$work" &
server=$!
for _ in $(seq 100); do
	[[ -f "$work/port" ]] && break
	sleep 0.1
done
[[ -f "$work/port" ]] || { echo "the stand-in server did not start" >&2; exit 1; }

# --- The workflow's own lines -------------------------------------------------

# line <subcommand>: the workflow's `run:` line that calls deploy.sh with it.
line() { sed -nE "s#^ +run: (platform/scripts/deploy\.sh $1( .*)?)\$#\1#p" "$workflow"; }
for sub in allowed deploy verify; do
	if [[ "$(line "$sub" | grep -c .)" != 1 ]]; then
		echo "deploy.yml must have exactly one line 'run: platform/scripts/deploy.sh $sub'" >&2
		exit 1
	fi
done

# step <subcommand> [NAME=value...]: run that line like the runner does, with
# only the given variables added. Output goes to $work/log.
step() {
	local sub="$1"
	shift
	: >"$work/output"
	(cd "$work" && env -u FLY_API_TOKEN -u APP_NAME -u COMMIT \
		PATH="$work/bin:$PATH" GITHUB_OUTPUT="$work/output" \
		GITHUB_EVENT_NAME=push GITHUB_REF=refs/heads/main "$@" \
		bash --noprofile --norc -eo pipefail -c "$(line "$sub")") >"$work/log" 2>&1
}
says() { grep -qF -- "$1" "$work/log"; }

# --- Only a push to main ------------------------------------------------------

check "a push to main is allowed" step allowed

forget() { rm -f "$work/fly-call" "$work/fly-config" "$work/fly-unchecked"; }
no_fly() { [[ ! -e "$work/fly-call" && ! -e "$work/fly-config" ]]; }
refused() {
	forget
	! step allowed "$@" && says "refusing to deploy" && says "make deploy" &&
		! step deploy APP_NAME=demo-app FLY_API_TOKEN=stand-in "$@" && says "refusing to deploy" &&
		no_fly
}
echo 0 >"$work/fly-call-exit"
echo 0 >"$work/fly-config-exit"
check "another branch is refused" refused GITHUB_REF=refs/heads/feature
check "a branch whose name ends in main is refused" refused GITHUB_REF=refs/heads/not/main
check "a tag is refused" refused GITHUB_REF=refs/tags/v1
check "a tag called main is refused" refused GITHUB_REF=refs/tags/main
check "a pull request is refused" refused GITHUB_EVENT_NAME=pull_request GITHUB_REF=refs/pull/1/merge
check "a pull_request_target run on main is refused" refused GITHUB_EVENT_NAME=pull_request_target
check "a manual run on main is refused" refused GITHUB_EVENT_NAME=workflow_dispatch

# --- fly deploy ---------------------------------------------------------------

deploy() { step deploy APP_NAME=demo-app FLY_API_TOKEN="${token-stand-in}"; }
has_arg() { grep -qxF -- "$1" "$work/fly-call"; }
no_yes() { ! grep -qxE -- '-y|--yes|--auto-confirm' "$work/fly-call"; }

forget
check "the deploy step runs" deploy
check "fly is asked to deploy" has_arg deploy
check "fly deploy runs in the app's folder" has_arg "$(cd "$work/app" && pwd -P)"
check "fly deploy gets --remote-only" has_arg --remote-only
check "fly deploy gets --ha=false" has_arg --ha=false
check "fly deploy gets the commit" has_arg "GIT_COMMIT=$commit"
check "fly deploy is not told to say yes to questions" no_yes
check "the commit is handed to the next step" grep -qxF "commit=$commit" "$work/output"

strict_call() {
	printf '%s\n' "$(cd "$work/app" && pwd -P)" config validate --strict --config fly.toml --app demo-app |
		diff - "$work/fly-config" >>"$work/log" 2>&1
}
check "fly.toml is checked strictly, in the app's folder" strict_call
check "the strict check runs before fly deploy" test ! -e "$work/fly-unchecked"

forget
echo 1 >"$work/fly-config-exit"
failed_strict() {
	! deploy && says "nothing was deployed" && says "did not accept fly.toml" &&
		[[ -e "$work/fly-config" && ! -e "$work/fly-call" ]]
}
check "a failed strict check stops the deploy with a message" failed_strict
echo 0 >"$work/fly-config-exit"

forget
empty_token() { ! token='' deploy && says "FLY_API_TOKEN is empty" && no_fly; }
check "an empty token is refused with a message" empty_token
echo 1 >"$work/fly-call-exit"
failed_deploy() { ! deploy && says "fly deploy failed"; }
check "a failed fly deploy fails the step" failed_deploy

# --- /healthz -----------------------------------------------------------------

limit=2
verify() {
	printf '%s\n' "$@" >"$work/answers"
	step verify APP_NAME=demo-app COMMIT="$commit" HEALTHZ_LIMIT_SECONDS=$limit HEALTHZ_PAUSE_SECONDS=0.2
}
# It must keep trying until the limit, and then say why it failed.
times_out() {
	local start=$SECONDS
	! verify "$@" && says "within ${limit}s" && ((SECONDS - start >= limit - 1 && SECONDS - start <= limit + 5))
}
no_answer() {
	local port
	port="$(cat "$work/port")"
	kill "$server" && wait "$server" 2>/dev/null || true
	server=
	times_out "200 ok $commit" && says "$port"
}

check "/healthz with the deployed commit passes" verify "200 ok $commit"
check "the old commit first and the deployed one later passes" verify "200 ok 0000000" "503 starting" "200 ok $commit"
check "an older commit fails after the limit" times_out "200 ok 0000000"
check "a longer commit that starts the same fails after the limit" times_out "200 ok ${commit}0"
check "a -dirty commit fails after the limit" times_out "200 ok $commit-dirty"
check "an error status fails after the limit, even with the right text" times_out "500 ok $commit"
check "no answer fails after the limit" no_answer

# --- The workflow's wiring ----------------------------------------------------

: >"$work/log"
has_line() { grep -qE "^ +$1\$" "$workflow"; }
token_once() { [[ "$(grep -c 'secrets\.' "$workflow")" == 1 ]]; }
check "the token is read in one place only" token_once
# job <name>: that job's lines in deploy.yml.
job() { sed -n '/^jobs:$/,$p' "$workflow" | awk -v want="  $1:" '/^  [a-z_-]+:$/ { on = ($0 == want) } on'; }
# Each job says itself what it may do, and that is only to read the repo.
only_reads() {
	[[ "$(job "$1" | awk '/^    [a-z]/ { on = ($0 == "    permissions:"); next } on && /^      [a-z]/')" == "      contents: read" ]]
}
check "the checks job may only read" only_reads checks
check "the deploy job may only read" only_reads deploy
# Besides the step that asks GitHub for this workflow's version, the deploy job
# runs only this repo's scripts and the pinned checkout.
no_app_code() {
	[[ "$(job deploy | grep -E '^ +(- )?(run|uses|working-directory):' |
		grep -vE 'run: platform/scripts/(deploy|install-flyctl)\.sh( |$)|uses: actions/checkout@')" == "        run: |" ]] &&
		job deploy | grep -A1 'run: |$' | grep -q '^ *jq -r '
}
check "the deploy job runs none of the app's code" no_app_code
check "the commit checked is the one the deploy step stamped" has_line 'COMMIT: \$\{\{ steps\.deploy\.outputs\.commit \}\}'
check "a running deploy is not cancelled by a newer one" has_line 'cancel-in-progress: false'

if ((failures > 0)); then
	echo "$failures rule(s) do not hold"
	exit 1
fi
echo DEPLOY-RULES-OK
