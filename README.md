# autoship-platform

autoship is a small, Heroku-ish platform for deploying many small personal and
BatterySense apps to Fly.io (and, later, a Docker host at home) with
consistent defaults: one container per app, SQLite on a volume, continuous
Litestream backups, and a shared deploy workflow. Improvements are made once
and picked up by every app.

It is the deploy half of a bigger aim: being able to tell an agent what is
wanted and have the how happen, inside rules enforced in code.

## What is here

| Path | What |
| --- | --- |
| `.github/workflows/checks.yml` | Shared checks for an app: its config, generated files, `go vet`, `go test`. |
| `.github/workflows/deploy.yml` | Shared deploy: the checks, then Fly, then proof that the new commit is live. |
| `scripts/` | What the deploy workflow runs: the deploy rules, and the install of a pinned flyctl. |
| `cmd/autoship-validate` | The validator for an app's config and for the registry. |
| `schema/` | JSON Schemas for `autoship.yaml` and `namespaces.yaml`. |
| `namespaces.yaml` | The registry: which app lives where. Names and IDs only, never a secret. |
| `tests/deploy_rules_test.sh` | Tests the deploy rules with stand-ins for Fly and the network. |

The nightly restore check and the broker come later (see the roadmap).

| Doc | What |
| --- | --- |
| [docs/design.md](docs/design.md) | The design: components, conventions, deploys, backups, access, credentials. |
| [docs/decisions.md](docs/decisions.md) | Decisions made so far, each with its reason. |
| [docs/roadmap.md](docs/roadmap.md) | What to build, in what order, and what is deferred until a trigger. |
| [docs/audit-2026-12.md](docs/audit-2026-12.md) | How the existing Fly apps differ, and what the template took from each. |

Apps start from [`autoship-template`](../autoship-template).

## Run the validator

From a checkout of this repo, with Go installed:

```sh
# An app: is autoship.yaml valid, and does fly.toml agree with it?
go run ./cmd/autoship-validate app ../my-app

# The registry: lists what is still blank. With --strict, blanks fail.
go run ./cmd/autoship-validate registry
go run ./cmd/autoship-validate registry --strict
```

It names the file and key of each problem and exits non-zero. For a valid app
it prints `name=<app name>`.

## Use the workflows in an app

> **Not usable yet.** Neither workflow has run for real: the deploy rules are
> tested only against stand-ins. Apps can call them only once the owner has
> made this repo public and tagged `v1`.

Always call a tag, never `@main`. Checks on pull requests, for example in
`.github/workflows/ci.yml`:

```yaml
name: ci
on:
  pull_request:
permissions:
  contents: read
jobs:
  checks:
    uses: j0hnsmith/autoship-platform/.github/workflows/checks.yml@v1
```

Deploy on a push to `main`, in `.github/workflows/deploy.yml`:

```yaml
name: deploy
on:
  push:
    branches: [main]
permissions:
  contents: read
jobs:
  deploy:
    uses: j0hnsmith/autoship-platform/.github/workflows/deploy.yml@v1
    secrets:
      FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}
```

- **Permissions:** `contents: read` is all either workflow needs.
- **Secret:** `FLY_API_TOKEN`, a repository secret in the app's repo, holding a
  Fly deploy token for that one app: `fly tokens create deploy --app <name>`,
  with `--expiry` to make it last less than its default 20 years. Copy the whole
  string, including `FlyV1 `.
  Pass it by name as above: `secrets: inherit` does not work for a repo with
  another owner. The broker replaces it later (roadmap step 10). `checks.yml`
  needs no secret; don't give it one, because it runs the app's own code.
- **The app** sits at the root of its repo, as in the template, with `go.sum`
  and the generated `*_templ.go` files committed.

**The first deploy is still manual.** Create the Fly app, its volume, bucket
and secrets, and run `make deploy` once, before turning the workflow on.

What to expect from a deploy:

- Anything but a push to `main` is refused. `make deploy` on your own machine
  remains the way to deploy by hand.
- It passes only when `https://<name>.fly.dev/healthz` returns `ok <commit>`
  for the deployed commit, within 5 minutes. A failure there does not roll the
  app back.
- Deploys of one app wait for each other. If several pushes are waiting, GitHub
  keeps the newest and cancels the rest. To stop waiting, cancel a run on the
  Actions page. Don't set `cancel-in-progress: true` in the app's own deploy
  workflow: it could stop a deploy half way.
- Re-running an old run deploys that old commit again.
- If Fly asks a question, such as whether to replace a machine whose volume is
  missing from `fly.toml`, the deploy stops. Run `make deploy` in a terminal to
  answer it.

## Change the workflows

```sh
bash tests/deploy_rules_test.sh   # needs git, curl and python3
actionlint                        # https://github.com/rhysd/actionlint
```

Actions are pinned to a full commit SHA with the version in a comment; flyctl's
version and checksum are in `scripts/install-flyctl.sh`. A change that would
break existing callers needs a new major tag.
