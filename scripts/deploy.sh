#!/usr/bin/env bash
# The rules of the shared deploy workflow (.github/workflows/deploy.yml), kept
# here so that tests/deploy_rules_test.sh can run them.
#
#   deploy.sh allowed        fail unless this run is a push to main
#   deploy.sh deploy <dir>   check the fly.toml of the app checked out in <dir>
#                            strictly, then deploy it; writes commit=<commit>
#                            to $GITHUB_OUTPUT
#   deploy.sh verify         wait until the running app reports $COMMIT
#
# GitHub sets GITHUB_EVENT_NAME, GITHUB_REF and GITHUB_OUTPUT. In a called
# workflow the first two describe the calling app's run.
set -euo pipefail

fail() {
	echo "::error::$*" >&2
	exit 1
}

allowed() {
	local event="${GITHUB_EVENT_NAME:-}" ref="${GITHUB_REF:-}"
	if [[ "$event" != push || "$ref" != refs/heads/main ]]; then
		fail "refusing to deploy: only a push to main is deployed, and this is '$event' on '$ref'. Merge to main, or run 'make deploy' yourself to deploy by hand."
	fi
}

deploy() {
	local dir="${1:?usage: deploy.sh deploy <dir>}" commit
	: "${APP_NAME:?the app name is missing}"
	allowed
	[[ -n "${FLY_API_TOKEN:-}" ]] ||
		fail "the secret FLY_API_TOKEN is empty: add a Fly deploy token for $APP_NAME to the app's repo (see autoship-platform's README)"

	cd "$dir"
	# The same stamp as `make deploy`. Worked out once: verify compares with
	# this value, it does not work out its own.
	commit="$(git rev-parse --short HEAD)"
	echo "commit=$commit" >>"$GITHUB_OUTPUT"

	# Without --strict, fly drops keys it does not know and deploys without
	# them, so a misspelt health check is simply not there. This is here and
	# not in checks.yml because fly refuses to run it without a token.
	fly config validate --strict --config fly.toml --app "$APP_NAME" ||
		fail "nothing was deployed: 'fly config validate --strict' did not accept fly.toml. Correct what it lists above and push again. If it lists nothing, the token may have expired. In an exceptional case the owner can deploy by hand with 'make deploy'."

	# No --yes: fly asks before it replaces a machine that has a volume when
	# fly.toml has lost its [mounts], and stopping there keeps the app's data
	# attached.
	fly deploy --remote-only --ha=false --app "$APP_NAME" --build-arg "GIT_COMMIT=$commit" ||
		fail "fly deploy failed. If it stopped because it needs a question answered, run 'make deploy' in a terminal and answer it there."
}

verify() {
	: "${APP_NAME:?the app name is missing}" "${COMMIT:?the deployed commit is missing}"
	# Not the app's own domain: for sso apps that is behind Cloudflare Access.
	local url="https://$APP_NAME.fly.dev/healthz"
	local limit="${HEALTHZ_LIMIT_SECONDS:-300}" pause="${HEALTHZ_PAUSE_SECONDS:-5}"
	local deadline=$((SECONDS + limit)) answer

	echo "waiting up to ${limit}s for $url to return 'ok $COMMIT'"
	while true; do
		# --fail makes an error status a failure whatever its body says.
		if answer="$(curl --silent --show-error --fail --max-time 10 "$url" 2>&1)" &&
			[[ "$answer" == "ok $COMMIT" ]]; then
			echo "$APP_NAME is running $COMMIT"
			return
		fi
		# %q keeps a strange answer on one line, so it cannot pass for a
		# workflow command in the log.
		printf 'not yet: %.200q\n' "$answer"
		((SECONDS < deadline)) || break
		sleep "$pause"
	done
	fail "$url did not return 'ok $COMMIT' within ${limit}s, so the deploy is not proven. Look at 'fly status' and 'fly logs' for $APP_NAME."
}

case "${1:-}" in
allowed | deploy | verify) "$@" ;;
*)
	echo "usage: deploy.sh allowed | deploy <dir> | verify" >&2
	exit 2
	;;
esac
