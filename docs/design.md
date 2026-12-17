# autoship design

Status: design agreed in conversation, December 2026. What is built so far is
in the [roadmap](roadmap.md). Decisions and their reasons are listed in
[decisions.md](decisions.md); build order is in [roadmap.md](roadmap.md).

Inspired by [StackRamp](https://github.com/bobbydeveaux/stackramp), adapted
for Fly.io, SQLite and Litestream.

## 1. Goal and scope

Deploy many small apps with consistent defaults, so that:

- a new app is cheap to create (minutes, not an evening of setup);
- every app with state is backed up, and the backups are proven to restore;
- an improvement made once is picked up by every app;
- an agent can create, change and ship an app inside rules enforced in code,
  without holding powerful credentials.

Not a heavy platform. Each piece must be useful on its own, and is built only
when a real app needs it (see the roadmap's triggers).

Out of scope here: the agent memory store, the front door and the agents
themselves (see §16). This repo is the deploy side.

## 2. Principles

- **Convention over configuration**, with overrides always possible.
- **One container per app.** The Go backend serves the frontend.
- **No Postgres.** SQLite on a volume, replicated by Litestream.
- **One machine per app.** A volume mounts on one machine; SQLite has one writer.
- **Namespaces everywhere.** Every resource belongs to exactly one namespace.
- **Credentials for jobs and agents are short-lived and narrow**, issued by one
  broker, never stored in app repos once the broker exists. The broker only
  issues them; the shared workflows do the work (D31). The one exception: the
  broker also creates the Tigris backup buckets and their keys (D36).
- **Rules are enforced in code, not prompts.**
- **Shared things are versioned**, so one change can't break every app at once.
- **Never delete data automatically.**

## 3. Namespaces

| Namespace | GitHub | Fly org | Cloudflare account | Tigris | Model access |
| --- | --- | --- | --- | --- | --- |
| `personal` | personal account (an org later, optional) | personal | personal | a bucket per app | own OpenRouter key and budget |
| `batterysense` | `batterysense` org | batterysense | batterysense (same login) | a bucket per app | own OpenRouter key and budget |
| previews (later) | n/a | previews | n/a | preview-seed bucket | none |

The broker (§11) belongs to no namespace: it has a Fly organisation of its own
(D29).

A `namespaces` registry file in this repo records, per namespace, the org
names, Cloudflare zone and account IDs, Access team domain and which app lives
where. Names and IDs only, no secrets. It is written by hand as things are
created. The broker does not read it: what may be granted is decided only by the
broker's own `registry.yaml` (§11, D30). This file is the reference for
everything else, such as the nightly restore check.

## 4. Components

- **`autoship-template`**: the repo every app starts from (§6).
- **`autoship-platform`** (this repo): shared GitHub workflows (CI, deploy,
  nightly restore check, and later provision), the config schema, the
  `namespaces` registry, and later generators and the Terraform foundation of
  each namespace (D34).
- **`autoship-broker`**: the broker's own repo, with its `registry.yaml` (§11).
- **Fly organisations**: one per namespace for production; one for the broker
  alone (D29); a separate org for PR previews later, so preview credentials can
  never reach production.
- **Tigris**: one bucket per app for its Litestream replica, with a key that
  can reach only that bucket. The broker's own key, one per namespace, creates and
  so owns them (D36). One read-only key per namespace (one Tigris organisation),
  across its backup buckets, for the nightly restore check.
- **Cloudflare**: DNS for every domain and Cloudflare Access for `sso` apps.
  One login, one account per namespace (each with its own Zero Trust team).
- **Tailscale**: the private network between home and Fly. Tags per namespace
  and role, ACLs enforce who reaches what.
- **The broker** (later, §11): the one place that issues credentials. It does
  nothing else, except that it creates the Tigris backup buckets those credentials
  are for (D36).
- **Home Docker VM** (later, §12): a second deploy target on Proxmox.

## 5. App config: `autoship.yaml`

Describes the app, not the cloud.

```yaml
name: complaints
namespace: batterysense
region: lhr
domain: complaints.batterysense.co.uk   # empty = <name>.fly.dev
access: sso                             # public | sso | (tailnet, later)
target: fly                             # fly | (home, later)
sqlite:
  allow_empty_on_restore_failure: false
vm:
  memory: 256
```

An app without state leaves out `sqlite`. Until the platform generates
`fly.toml` from this file (roadmap: deferred until ~8–10 apps), `fly.toml` is
hand-maintained and must agree with it.

## 6. Runtime shape (the template)

- Go (one version across all apps, bumped by template release), templ for
  HTML, Datastar over SSE for live updates. Static files, including a pinned
  `datastar.js`, are embedded in the binary. Generated `*_templ.go` files are
  committed; CI fails if they are stale. No Node in the image.
- Frontend-only sites use the same Go skeleton (no separate nginx/Caddy
  shape), so every app has one runtime shape, one health check and the same
  access middleware.
- Image: `golang:<ver>-alpine` build stage, `alpine` runtime, `CGO_ENABLED=0`
  with `modernc.org/sqlite`, time zones embedded (`time/tzdata`).
- Port 7001, region `lhr`, JSON logs to stdout.
- Scale to zero: `auto_stop_machines = "stop"`, `min_machines_running = 0`.
  An open Datastar stream keeps a machine awake. Public business sites may
  override (the BatterySense website keeps one machine running).
- `/healthz` touches the database and returns `ok <commit>`. The commit is
  stamped at build time; the binary refuses to serve on Fly with an `unknown`
  or `-dirty` commit, and `make deploy` refuses a dirty tree.
- Migrations: `migrations/NNNN_name.sql`, embedded, applied by the app at
  startup, tracked with `PRAGMA user_version`. Never edited after deploy.
- Volume at `/data`, 14-day Fly snapshots, `kill_timeout = 30s` with a
  graceful shutdown that also ends open SSE streams.
- Every app has the same Makefile targets (`setup`, `generate`, `dev`, `test`,
  `lint`, `deploy`, `restore-check`) and an `AGENTS.md` with the conventions.

## 7. Start script and restore rules

1. No `DATABASE_PATH`: run the app directly.
2. Refuse to start without `LITESTREAM_*` credentials.
3. If the volume has no database, restore with
   `-if-db-not-exists -if-replica-exists` inside `timeout 60`:
   - no replica (first deploy): start empty — correct;
   - replica exists but restore fails or times out: **refuse to start**
     (fail closed). Serving an empty database would fork the data's history.
     Apps whose data can be rebuilt opt out with
     `allow_empty_on_restore_failure: true`.
4. Run the app under `litestream replicate -exec`, which forwards SIGTERM.

Litestream: one pinned version (installed per architecture, checksum
verified), v0.5 config format only (`replica:` with `url:`), credentials named
`LITESTREAM_*` (never the generic `AWS_*`), sync every 60s, daily snapshots
kept 30 days (overridable per app).

## 8. Access modes

| Mode | Who can reach it | How | Scale to zero |
| --- | --- | --- | --- |
| `public` | anyone | nothing in front | yes |
| `sso` | people allowed by the namespace's Access policy | Cloudflare Access; the app verifies `Cf-Access-Jwt-Assertion` | yes |
| `tailnet` (later) | tailnet identities | `tsnet` in the binary, `WhoIs` identity, no public IP | **no**, always on |

- `sso` is the default for anything private. The app must verify the Access
  token itself, because `<name>.fly.dev` is still public.
- BatterySense policy: anyone at `@batterysense.co.uk` by emailed one-time
  code (partners' addresses forward to their Gmail via MXroute; removing the
  address removes access), plus the owner's GitHub login.
- Personal policy: the owner only.
- `/healthz` is the only unauthenticated path (Fly checks don't pass through
  Cloudflare) and returns only `ok <commit>`.
- Every state-changing request must be same-origin (`Sec-Fetch-Site`, falling
  back to `Origin`), in shared middleware.
- `tailnet` mode is deferred: its only user (hammerfall) is being retired. The
  pattern is documented in [audit-2026-12.md](audit-2026-12.md).

## 9. Datastar and SSE

- Every long-lived stream goes through one helper that sends a keep-alive
  every 30s from the same loop as the events. Cloudflare closes connections
  silent for ~100s; a second goroutine writing keep-alives could corrupt a
  half-written event.
- Fly concurrency is counted in connections with limits well above a few open
  tabs (soft 100, hard 150), because each stream holds one.
- Shutdown closes a channel the helper watches, so streams end promptly
  instead of holding `Shutdown` until `kill_timeout`.

## 10. Deploys

**v0 (now):** `make deploy` from a clean tree: `fly deploy --remote-only
--ha=false --build-arg GIT_COMMIT=<sha>`, then check `/healthz` returns the
commit. First deploy is manual (create app, volume, bucket, secrets) until
`provision.yml` exists (below). From roadmap step 7 on, create the bucket with the
namespace's broker key, so that this key owns it (D36).

**v1 (shared workflow):** each app's workflow calls
`autoship-platform/.github/workflows/deploy.yml@v1`. On push to `main` it runs
two jobs, each on a fresh runner.

The **checks job** runs the app's own code, so it may only read the repo and
never gets a credential. Pull requests run the same checks.

1. validate `autoship.yaml` against the schema, and `fly.toml` against it;
2. `go tool templ generate` + `git diff --exit-code`, `go vet`, `go test`.

The **deploy job** runs only if the checks pass. It alone gets the Fly deploy
token, and it runs none of the app's code on the runner.

3. get a deploy token (from the broker, see §11; until then a repo secret).
   Later, also check that the app exists (below);
4. `fly config validate --strict` on the app's `fly.toml`, because without
   `--strict` flyctl silently drops keys it doesn't know. It is in this job
   because flyctl refuses to run it without a token;
5. `fly deploy --remote-only --ha=false` with the commit stamped;
6. poll `/healthz` until it returns the deployed commit, or fail.

Two jobs, because any code in a job that may ask GitHub for an identity token
(`id-token: write`, which the deploy job needs once the broker exists) can ask
for one. The app's tests, or a bad dependency, must not be able to.

Getting the deploy token from the broker arrives as tag `v2` of the shared
workflow (planned), and each app's calling workflow must then grant
`id-token: write`: a called workflow can only lower the permissions it is given.

GitHub environments (protected `production` with `main`-only secrets) are
**not used**: in private repos they need GitHub Pro/Team. The broker gives a
stronger guarantee for free.

Apps pin a tag, never `@main`; upgrading an app is a one-line change.

### Deploy and provision

Two shared workflows do the work on resources, each with only the credentials its
job needs (D32). The one exception is the app's backup bucket and its key, which
the broker creates when `provision.yml` asks (D36). Today only `deploy.yml`
exists, with a repo secret. Its app-exists check, `provision.yml` and the broker
are planned (roadmap steps 10 and 11).

| | `deploy.yml` | `provision.yml` (planned) |
| --- | --- | --- |
| Runs | on every push to `main` | when `autoship.yaml` changes on `main`, or by hand (`workflow_dispatch`) from `main` |
| Does | checks that the app exists, deploys it, proves the commit is live | creates what the app needs and is missing; asks the broker for the backup bucket and its key |
| Asks the broker at | `POST /v1/tokens/deploy` | `POST /v1/tokens/provision` |
| Gets | a Fly deploy token for its one app, about 15 minutes | a short-lived Fly org token; a Cloudflare token for the app's zone, with DNS and Access permissions; the app's own Litestream key; later, Tailscale keys |
| Secret values | none | the app's new Litestream key, once, masked (§15) |

- **Deploy never creates an app.** Its first step will be a read-only check that
  the app exists. If not, it fails with "run provision". A token cannot be made
  for an app that doesn't exist, so a refusal at the token step for that reason
  must give the same message.
- **One concurrency group per app**, so deploy and provision of one app never
  run at the same time. By default GitHub
  [cancels the older waiting run](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/control-workflow-concurrency)
  when a newer one joins the group, unless the group sets `queue: max`; a
  waiting provision run must not be lost that way.
- **The provision job runs none of the app's code**, for the same reason as the
  deploy job.

**How provision works (D33).** It is a script that can be run again at any time,
and it keeps no state file. It works out every name from `autoship.yaml`
([resource names](#resource-names)) and looks up everything else.

- Each step is "get, and create if missing", never "create and ignore the
  error".
- The backup bucket and its key are the broker's to create (D36). The job sets the
  key it gets back as the app's Fly secrets (§15).
- Only two things are compared and updated: the DNS record's target and the
  Access policy. Everything else is created once.
- It never deletes anything. Removing an app from the platform leaves its volume
  and bucket in place.
- A run that fails halfway is fixed by running it again. If it lost a Litestream
  key on the way, the next run needs a new one; who revokes the lost one is
  [open](roadmap.md#open-questions).

*Not settled:* the foundation below also covers Access policies. Cloudflare has
[policies that several applications share](https://developers.cloudflare.com/cloudflare-one/access-controls/policies/policy-management/),
which would fit one policy per namespace (§8), but which policies the foundation
owns and which ones provision updates has not been decided.

**The foundation of a namespace (D34, later)** is the only use of
Terraform/OpenTofu: Cloudflare zones, mail records and Access policies,
Tailscale tags and ACLs, and GitHub org settings. It is kept in this repo, run
by hand by the owner, with its state in a Tigris bucket and no secrets in that
state. Apps' own resources are never in it.

### Resource names

Every name comes from `autoship.yaml`, so any run can find what an earlier run
made (D33).

| Resource | Name or how it is found |
| --- | --- |
| Fly app | `name` |
| Fly volume | `<name>_data`, with each `-` in the name turned into `_` |
| Certificate (Fly) | `domain` |
| DNS record | `domain`, pointing at `<name>.fly.dev` |
| Cloudflare zone | looked up by name, from `domain` |
| Access application | found by `domain` |
| Tigris bucket | `autoship-<namespace>-<name>`, created by the broker (D36) |
| Litestream key | held as the app's `LITESTREAM_*` Fly secrets |

An app gets only what its config asks for: no volume, bucket or key without
`sqlite`, no certificate or DNS record without `domain`, and an Access
application only with `access: sso`.

Limits these names bring (read in the providers' documentation, December 2026;
not tried):

- **Volume:** [at most 30 lowercase letters, digits and underscores](https://docs.fly.io/api/machines/volumes/create-volume.md)
  (documented). `_data` takes 5, so **an app with a database can have a name of
  at most 25 characters**, and the validator enforces that.
- **Bucket:** [3 to 63 characters](https://www.tigrisdata.com/docs/buckets/bucket-rules.md),
  lowercase letters, digits, dots and hyphens (documented). That leaves 45 for
  the app's name in `personal` and 41 in `batterysense`. The registry is stricter
  and refuses a dot: the pinned Litestream puts a dotted bucket in the path of the
  address, which
  [Tigris is ending](https://www.tigrisdata.com/blog/virtual-hosted-urls/) for new
  buckets, so the nightly restore check could not read it.
- **Fly app:** [unique across all of Fly](https://docs.fly.io/api/machines/apps/create-app.md)
  (documented). No length limit was found in Fly's documentation (not
  confirmed); the schema's 63 is the limit of a DNS label.

Bucket names are
[unique across all of Tigris](https://www.tigrisdata.com/docs/buckets/bucket-rules.md)
too (documented: "buckets are global, each requiring a unique name"). So either
name may already belong to a stranger, and that bucket or app must never be used:

- **Bucket:** the broker refuses any bucket its own key does not own, a stranger's
  or one made with another key, with a clear message that provision shows (D36).
- **Fly app:** provision finds this out itself, and stops with a clear message.

## 11. The broker (later)

The single place that grants credentials, for CI and agents. It **only issues
credentials** (D31): it verifies who is asking, applies its registry's rules,
returns short-lived, narrow credentials and logs every grant. The only provider
API calls it makes are the ones that create credentials: Fly tokens and per-job
Cloudflare tokens. It never creates, changes or deletes resources; the shared
workflows do that (§10).

**The one exception is Tigris backup buckets (D36).** There the broker creates the
bucket, the app's Litestream key and the key's policy, because Tigris lets only the
key that created a bucket, or an organisation Admin, manage it. The Litestream key
is also the one credential it issues that is not short-lived.

The broker is not in the data path. If it is down, new deploys stop, and so will
provisioning and the nightly check once they depend on it, but running apps carry
on. Its code and its own design are in the `autoship-broker` repo.

Why it is needed (checked by the owner, December 2026):

- **Fly cannot check GitHub's OIDC tokens.** Its OIDC support is outbound only:
  Fly Machines get tokens for AWS, GCP and Vault. A community request for GitHub
  OIDC (February 2024) got no staff reply.
- **Nor can Cloudflare's API.** Its own GitHub Action uses a stored API token. So
  the broker issues Cloudflare tokens too.
- **The model is StackRamp's** use of GCP Workload Identity, but stricter:
  StackRamp trusts any repo of the owner, on any branch, with a project-wide
  admin service account.

| Endpoint | Returns | Called by |
| --- | --- | --- |
| `POST /v1/tokens/deploy` | a Fly deploy token for one app | `deploy.yml` |
| `POST /v1/tokens/provision` | the provision credentials (§10) | `provision.yml` |

Broker v0 builds only the first (roadmap step 10). The nightly restore check will
need a request of its own for its read-only key; its endpoint and its checks are
[open](roadmap.md#open-questions).

**What may be granted.** The broker's own `registry.yaml`, in the
`autoship-broker` repo, alone decides it (D30), so every change to what may be
granted is reviewed there. It also says which repos may provision as well as
deploy. The broker does not read `namespaces.yaml` (§3).

**CI identity (GitHub OIDC).** The deploy or provision job requests an OIDC token
(`permissions: id-token: write`, on that job only; §10) and presents it. For
both kinds of request the broker checks:

- signature against GitHub's keys;
- `repository_id` and owner are in `registry.yaml` (IDs, so a recreated repo
  with the same name doesn't pass);
- `ref == refs/heads/main` for production;
- `job_workflow_sha` is an approved commit, because a tag can be moved;
- `runner_environment` is `github-hosted`, so a job on someone's own machine
  gets nothing.

And these depend on the kind of request:

| Check | Deploy | Provision |
| --- | --- | --- |
| `job_workflow_ref` | this repo's `deploy.yml` at an approved tag | this repo's `provision.yml` at an approved tag |
| `event_name` | `push` | `push` or `workflow_dispatch` |
| `registry.yaml` | the repo may deploy this app | the repo may also provision |

Because of `job_workflow_ref`, an app repo cannot obtain a token by editing its
own workflow file, and a deploy job cannot obtain the provision credentials.

**Deploy tokens.** The broker maps repo → app → namespace (from `registry.yaml`)
and mints a deploy token for that one app with ~15 minute expiry, through the
`deploy_token` endpoint of Fly's Machines API
(`POST /v1/apps/<app>/deploy_token`). *Not yet confirmed:* that this endpoint
accepts an organisation token, which is what the broker would hold. The owner
will test it. `pull_request` events can only obtain tokens for the previews org.

**Provision tokens (after v0).** The provision job gets the credentials listed in
§10, for its own app's namespace and zone. Each Cloudflare token is made for one
job, by a token whose only permission is creating tokens (§15). One part is open
(see the [roadmap](roadmap.md#open-questions)): whether Fly lets the broker make a
short-lived org token from its long-lived one.

**Backup buckets and keys (after v0, D36).** The broker holds one ordinary Tigris
key per namespace, never an Admin key.

- For a provision request it creates the app's bucket and its Litestream key, with
  read/write on that bucket only, and returns the key to the job.
- For the nightly check it creates a read-only key per run, across the backup
  buckets of one namespace, that stops working after about an hour. A background
  job deletes expired keys the broker created: that revokes a credential and
  deletes no data (D24).
- It rotates Litestream keys. How its own key is rotated is
  [open](roadmap.md#open-questions), because deleting a bucket's creating key
  leaves the bucket manageable only by an Admin.

**Agent identity (later).** Agents call the broker over the tailnet and are
identified by Tailscale `WhoIs` tags (`tag:agent`). Rules decide which
credentials each identity may obtain (e.g. one that can create repos in the
batterysense org; never one that deploys to production). The agent then does the
work itself.

**Operational rules.** Runs publicly (GitHub-hosted runners must reach it), on
Fly in an organisation of its own, because whoever holds an organisation's token
can redeploy every app in it and read its secrets (D29). Grants nothing without a
valid signed identity; all it does unasked is delete expired keys it created.
Very little code, nothing else alongside it. Every grant is logged (to the
agent store once it exists). The owner keeps personal Fly/GitHub/Cloudflare
logins for break-glass; agents never get them.

## 12. Home target (later)

For things that can catch up after downtime, need the local model, or need
home services. Same template and conventions; only the last hop differs.

- One Docker VM on Proxmox (a VM, not LXC), Compose stack per app: the app
  plus a Tailscale sidecar giving it `<name>.<tailnet>.ts.net`.
- A small **deploy agent** on that VM, listening only on the tailnet, with a
  narrow interface: deploy image X for app Y; store secret for app Y.
- The broker's only part is to issue the Tailscale key; the workflow does the
  rest (D25).
- Deploy: build and push to GHCR (job token) → the job swaps its OIDC token at
  the broker for a single-use Tailscale key tagged `tag:ci` → joins the tailnet
  → POSTs app + image digest + its OIDC token to the deploy agent → the agent
  verifies the OIDC token itself (reachability is not authorisation), pulls,
  writes Compose, `docker compose up -d`, waits for `/healthz`, rolls back to
  the previous digest on failure.
- Secrets for home apps come from `provision`, which joins the tailnet in the
  same way and hands them to the deploy agent's encrypted store. The broker does
  not hold them or send them to the agent; it only issues the app's Litestream key
  to `provision` (D36).
- Optional: CI on home runners, on a separate runner VM (`tag:ci`): just-in-time
  runners that register with a short-lived credential from the broker, fresh
  container per job, per-repo cache writable only by `main` builds.

## 13. Backups

- Every production SQLite app replicates continuously to its own bucket.
- **Nightly restore check** (`.github/workflows/restore-check.yml`, which runs
  `cmd/autoship-restore-check`): for each `active` app in `namespaces.yaml`
  with a backup bucket, restore the latest replica, run `PRAGMA
  integrity_check`, and report the backup's age: the time of its newest
  replicated change. This is what proves backups work.
  - First it wakes those apps: one request to each
    `https://<fly_app>.fly.dev/healthz`, all at once (Fly starts a stopped app on
    a request), then one wait of 3 minutes (flag `-wait`; `-wake-address` is for
    tests). The requests carry no credentials and follow no redirects. An app
    that does not answer with status 200, or has a blank `fly_app`, gets a
    warning by name and its backup is still checked.
  - It fails when a restore fails, when the integrity check is not ok, or when
    the backup is older than the app's own limit, the optional
    `backup_max_age` in `namespaces.yaml`. About `2h` is recommended for every
    app that writes the template's heartbeat (a row when it starts and every
    hour): woken, it has something fresh to replicate, so an old backup is a
    broken one. A backup that broke within those two hours shows up the next
    night.
  - Leave the limit out for an app without the heartbeat: it can go days without
    a write, so a limit would give false alarms. Without a limit the age is only
    reported, and replication that has stopped shows only as a growing age.
  - Apps whose bucket is still blank are skipped with a warning. A run that
    checked no app at all fails, because it proves nothing.
  - It only reads the buckets, with the nightly check key (§15). That key is made
    by hand for now ([README](../README.md#what-the-owner-sets-up)); later the
    broker creates one per run. One key covers one namespace, so a run that covers both
    needs two (D36).
- Later, for previews: the nightly job runs each app's anonymisation script
  and uploads a scrubbed copy to the preview-seed bucket. Previews never read
  production data.
- UK GDPR: personal data copied anywhere remains the owner's responsibility;
  hence scrubbing.

## 14. DNS and domains

- All DNS on Cloudflare; Namecheap remains registrar until each domain is
  transferred (.uk transfers are free and add no year, so any time is fine;
  turn on auto-renew).
- Proxied (orange): anything behind Access, optionally public business sites.
  DNS-only (grey): anything mail-related (MXroute), non-HTTP, and the
  `_acme-challenge` CNAMEs Fly gives for DNS-validated certificates.
- Proxied records are CNAMEs to `<app>.fly.dev`. SSL mode **Full (strict)**
  (Flexible loops with `force_https`).
- **First-level names only** (`complaints.batterysense.co.uk`): the free
  certificate doesn't cover `*.apps.example.com`.
- Personal apps default to `<name>.fly.dev` (no DNS step) unless they need
  `sso`, which requires a domain in Cloudflare.

## 15. Credentials

**Held long-term.** The broker does not exist yet; until it does, the repo secret
in the last row stands in for it.

| Credential | Scope | Lives in | Used by |
| --- | --- | --- | --- |
| Fly org tokens | one org each, one per namespace | broker only | broker, to issue Fly tokens |
| Cloudflare token that creates tokens | its only permission is creating tokens; see the risk below | broker only | broker, to issue Cloudflare tokens |
| Broker's Tigris key | one per namespace, ordinary (standard) scope, never Admin; owns every backup bucket of its namespace (D36) | broker only, as a Fly secret; made and used by hand from roadmap step 7 until the broker takes it over | broker, to create backup buckets and Tigris keys |
| Tailscale OAuth client (later) | issue tagged keys | broker only | broker, to issue Tailscale keys |
| GitHub App key (later) | org/repo admin as needed | broker only | broker, to issue GitHub tokens |
| Litestream key | read/write on one app's bucket, nothing else | Fly secrets (`LITESTREAM_*`) | Litestream |
| App runtime secrets | per app | Fly secrets | the app |
| Nightly check key, until the broker issues it | read the backup buckets of one namespace (one Tigris organisation), each named in its policy; default allowed operations off | this repo's secrets (`BACKUP_READ_ACCESS_KEY_ID`, `BACKUP_READ_SECRET_ACCESS_KEY`) | nightly job |
| Local restore key | read-only, one bucket | `.env` (never in files) | `make restore-check` |
| Fly deploy token, until broker v0 | one app, 90 days | the app's repo secret, or the local `fly` login | deploy workflow, `make deploy` |

**Issued per job by the broker** (planned). All are short-lived except the
Litestream key, which the job stores as the app's Fly secrets.

| Credential | Scope | Issued to |
| --- | --- | --- |
| Fly deploy token | one app, ~15 minutes | deploy job |
| Fly org token | every app in one namespace's org, short expiry (not confirmed that Fly allows it) | provision job |
| Cloudflare token | the app's zone, DNS and Access permissions | provision job |
| Litestream key | read/write on the app's backup bucket (D36) | provision job |
| Nightly check key | read the backup buckets of one namespace, about 1 hour (D36) | nightly job |
| Tailscale key (later) | single use, tagged | home deploys and their provision job |

**Risks to know about:**

- **The provision job is powerful while it runs.** It holds a Fly org token for a
  whole namespace, so anything able to run `provision.yml` at an approved tag
  could redeploy every app in that namespace for those minutes. The owner
  accepted this (December 2026). It is why provision is separate from deploy,
  runs rarely and needs its own permission in the broker's registry.
- **The broker can reach both an app's live data and its backups.** For each
  namespace it will hold a Fly org token, which controls the apps and their volumes,
  and the Tigris key that owns every backup bucket (D36). Someone who took over the
  broker could destroy both. Whether a copy of the backups should be kept somewhere
  the broker cannot reach is [open](roadmap.md#open-questions).
- **The Cloudflare token that creates tokens is one of the broker's most powerful
  credentials** if it belongs to a user. Cloudflare says such a token
  ["can create tokens with access to any of a user's resources"](https://developers.cloudflare.com/fundamentals/api/how-to/create-via-api/)
  (documented), so "only creating tokens" is no limit in practice. One login
  holds both namespaces' accounts (D19), so it would reach both. Cloudflare also
  has tokens that
  [belong to an account](https://developers.cloudflare.com/fundamentals/api/get-started/account-owned-tokens/);
  how much one of those can hand on is not confirmed.

Never: personal tokens in CI; keys written into config files; `AWS_*` names
for Litestream.

### How secrets reach apps

Apps read their secrets from Fly secrets, which persist across deploys. So a
deploy never carries a secret value (D35).

- **Secrets the owner supplies** (an API key, say) are set once as Fly secrets:
  by hand now, later through a "set secret" workflow started by hand.
- **The backup key** is made by the broker (D36). When `provision` asks, the broker
  creates the app's bucket and a Litestream key that can read and write that bucket
  only, and returns the key. The job sets it as the app's `LITESTREAM_*` Fly secrets
  (D11). It does not use `fly storage create`, which sets `AWS_*` names. The key
  passes through the job once, masked in the log.
- A new Tigris key can also create buckets and keys until its
  [default allowed operations](https://www.tigrisdata.com/docs/iam/manage-access-key.md)
  are off (documented), so the broker creates Litestream keys without them. That
  such a key can run Litestream is still to verify (D36). For a key made by hand,
  the `tigris` CLI has
  [`--default-permissions disable`](https://www.tigrisdata.com/docs/cli/access-keys/create.md)
  (documented).
- **Secrets of home apps** (later) also come from `provision` (§12).

Until `provision.yml` exists, the owner does these steps by hand, creating the
bucket and its key with the namespace's broker key (D36).

## 16. Context: the wider system

autoship is one part of a home setup aimed at "say what is wanted; the how
happens":

- an **agent memory store** (markdown records in git as the source of truth,
  a SQLite index for search, all writes through a store service that enforces
  who may write what; coordination state stays inside each runtime);
- a **front door** the owner talks to (Claude Code in a Proxmox VM at first);
- **devflow** for software work, and standing agents (email triage, enquiry
  drafts) using MCP servers on the tailnet;
- a **model gateway** (LiteLLM) in front of a local M2 and OpenRouter, with a
  key and budget per namespace.

These sit at home on Proxmox, on the tailnet. They use autoship to ship apps
and the broker to obtain credentials; autoship does not depend on them.

## 17. Known limitations

- A few seconds of downtime per deploy (one machine).
- No horizontal scaling for SQLite apps.
- Cold starts after idle (sub-second for small Go apps).
- Neither Fly nor Cloudflare's API accepts GitHub's OIDC tokens, hence the broker
  (§11).
- Everything depends on the owner's home setup for agents; production apps on
  Fly keep running without it.
