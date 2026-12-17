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
| `.github/workflows/deploy.yml` | Shared deploy: the checks, a strict check of `fly.toml`, then Fly, then proof that the new commit is live. |
| `.github/workflows/restore-check.yml` | Nightly proof that each app's backup restores. |
| `scripts/` | What the deploy workflow runs: the deploy rules, and the install of a pinned flyctl. |
| `cmd/autoship-validate` | The validator for an app's config and for the registry. |
| `cmd/autoship-restore-check` | The restore check that the nightly workflow runs. |
| `schema/` | JSON Schemas for `autoship.yaml` and `namespaces.yaml`. |
| `namespaces.yaml` | The registry: which app lives where. Names and IDs only, never a secret. |
| `tests/` | Tests of the deploy rules and of the restore check, with nothing real touched. |
| `Makefile` | Commands for working on this repo; plain `make` lists them. `make test` runs the Go tests and the deploy rules test. |

Two parts come later (see the roadmap): a second shared workflow,
`provision.yml`, which will create what an app needs, and the broker, in its own
repo, `autoship-broker`, which issues the credentials the workflows use. The broker
creates no resources, with one exception: each app's Tigris backup bucket and its
key ([D36](docs/decisions.md)).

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
> tested only against stand-ins. This repo is public, so apps can call them as
> soon as the owner has tagged `v1`.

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
  Fly deploy token for that one app. Make it with:

  ```sh
  fly tokens create deploy -a <app> -x 2160h
  ```

  Always give `-x`: without it the token lasts 20 years. `2160h` is 90 days.
  **Once it expires, deploys fail until you make a new token and set the secret
  again**; the app itself keeps running. Copy the whole string, including
  `FlyV1 `.

  Pass it by name as above: `secrets: inherit` does not work for a repo with
  another owner. The broker replaces it later (roadmap step 10). `checks.yml`
  needs no secret; don't give it one, because it runs the app's own code.
- **The app** sits at the root of its repo, as in the template, with `go.sum`
  and the generated `*_templ.go` files committed.

**The first deploy is still manual.** Create the Fly app, its volume, bucket
and secrets, and run `make deploy` once, before turning the workflow on. From
roadmap step 7 on, create the bucket with the namespace's broker key, so that this
key owns it (D36). Later `provision.yml` does all this, and gets the bucket and its
key from the broker (roadmap step 11).

What to expect from a deploy:

- Anything but a push to `main` is refused. `make deploy` on your own machine
  remains the way to deploy by hand.
- Before deploying it runs `fly config validate --strict`, which refuses any key
  in `fly.toml` that Fly does not know. Without it Fly ignores such a key
  silently. Nothing is deployed when it fails.
- **Pull-request checks cannot run that strict check**: flyctl needs a token for
  it and they hold none. So a misspelt key shows up only at the deploy. To find
  it earlier, run `fly config validate --strict` in the app's folder while
  logged in to Fly.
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

## The nightly restore check

> **Not running yet.** It needs the key and the two secrets below. The key
> set-up comes from Tigris's documentation; these steps have not been tried on a
> real account, and waking a real app has not been tried either.

`.github/workflows/restore-check.yml` runs every night, and by hand from the
Actions page. For each `active` app in `namespaces.yaml` it restores the latest
backup, runs SQLite's integrity check and reports the backup's age. It only
reads the buckets: it never writes to or deletes from one.

Before reading any backup it wakes the apps it is going to check: one request to
each `https://<fly_app>.fly.dev/healthz`, all at once with up to 2 minutes to
answer, then one wait of 3 minutes. That gives an app that writes the template's
heartbeat (a row when it starts and every hour) a fresh change to back up.

- It **fails** if a restore fails, if the integrity check fails, or if the
  backup is older than the app's `backup_max_age` in `namespaces.yaml` (a
  duration such as `48h`).
- Set `backup_max_age` to about `2h` for every app that writes the heartbeat:
  an old backup then means a broken one. Leave it out for an app without the
  heartbeat (not yet on the new template). Such an app can go days without
  writing, so a limit would give false alarms; its age is only reported, and a
  backup that has stopped still passes.
- With a `2h` limit, a backup that broke within the last two hours passes, and
  fails the next night.
- An app that does not answer with status 200, or whose `fly_app` is still blank,
  gets a warning by name, and its backup is checked all the same. The warning
  alone does not fail the run: this is not an uptime monitor.
- An app with blanks in the registry is skipped with a warning.
- A run that checked no app at all fails, because it proves nothing. Until the
  registry is filled in, that is every run.

```sh
go run ./cmd/autoship-restore-check    # needs the two variables below
bash tests/restore_check_test.sh       # needs no key
```

`-wait` sets how long it waits after waking the apps. `-wake-address` points the
requests somewhere else, for tests.

### What the owner sets up

This key, made by hand, is the interim. Later the broker creates a read-only key
for each run, which stops working after about an hour (D36). Until it does, keep to
these steps.

One read-only key, made in the [Tigris console](https://console.storage.dev)
while signed in as an admin of the organisation that holds the backup buckets:

1. Create an access key with no bucket role, because a policy can only add to a
   role, never narrow it. If the console insists on a role, choose **ReadOnly**
   on the backup buckets.
2. Turn its **Default allowed operations** off. Until then the new key can still
   create buckets and other keys.
3. Create this policy and attach it to the key. Name every backup bucket twice,
   once for the bucket and once for its objects:

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       {
         "Effect": "Allow",
         "Action": ["s3:ListBucket", "s3:GetObject"],
         "Resource": [
           "arn:aws:s3:::FIRST-BACKUP-BUCKET",
           "arn:aws:s3:::FIRST-BACKUP-BUCKET/*",
           "arn:aws:s3:::SECOND-BACKUP-BUCKET",
           "arn:aws:s3:::SECOND-BACKUP-BUCKET/*"
         ]
       }
     ]
   }
   ```

4. Save the key as two secrets of this repo, `BACKUP_READ_ACCESS_KEY_ID` and
   `BACKUP_READ_SECRET_ACCESS_KEY`. Never write it in a file here.

**Add each new app's bucket to the policy.** Tigris does not accept `*` in a
policy's bucket name, so a bucket that is not named cannot be read and its check
fails. ([Policies](https://www.tigrisdata.com/docs/iam/policies.md),
[keys](https://www.tigrisdata.com/docs/iam/manage-access-key.md).)

**One key covers the buckets of one Tigris organisation.** Tigris follows Fly's
organisations, so a key made in `personal` cannot check BatterySense's backups,
or the other way round. Don't share a bucket with the other organisation's key
to get round this: a shared key
[can also write and delete](https://www.tigrisdata.com/docs/buckets/sharing.md#external-permissions).

### It can stop without telling you

GitHub
[turns scheduled workflows off](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#schedule)
in a public repo after 60 days without activity in the repo. No run then means
no failure either. To switch it on again: Actions page, choose the workflow,
**Enable workflow**; or `gh workflow enable restore-check.yml`.

## Change the workflows

```sh
bash tests/deploy_rules_test.sh   # needs git, curl and python3
actionlint                        # https://github.com/rhysd/actionlint
```

Actions are pinned to a full commit SHA with the version in a comment; flyctl's
version and checksum are in `scripts/install-flyctl.sh`. A change that would
break existing callers needs a new major tag.
