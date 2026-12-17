# Decisions

Each decision has the reason it was made. They stand until the owner changes
them. Numbers are stable; superseded decisions stay, marked as such.

## Structure

**D1. Namespaces are the organising idea everywhere.** `personal` and
`batterysense`, each with its own GitHub org (personal account for now), Fly
org, Cloudflare account, Tigris buckets, OpenRouter key and rules.
*Why:* the business can be handed over or audited without untangling it, and
agents get one simple rule: work in a namespace touches only its resources.

**D2. The template and the platform are separate repos** (`autoship-template`,
`autoship-platform`) under `~/projects/autoship/`. Plain names.
*Why:* different jobs (starting point vs shared, versioned machinery); plain
names need no explanation to agents.
*Corrected 2026-12-17:* there are three repos: the broker has its own,
`autoship-broker`.

**D3. Build only what a real app needs; defer the rest behind a trigger.**
*Why:* with no pressing pain, the risk is the platform becoming the project.
The measure is time from "I want X" to X running without the owner.

## Runtime

**D4. One template, always Go, SQLite optional.** No separate template for
apps without a database; no separate static-site shape.
*Why:* one runtime shape, one health check, one access layer; differences live
in `autoship.yaml`.

**D5. templ and Datastar in every app.** templ pinned via the `go.mod` `tool`
directive; generated files committed; `datastar.js` vendored and pinned.
*Why:* the owner will use both everywhere; pinning makes output identical for
people, CI and agents; no CDN dependency.

**D6. Alpine runtime image, `CGO_ENABLED=0`, `modernc.org/sqlite`, embedded
tzdata.**
*Why:* no glibc needed; alpine still has `sh`, `timeout` and `sqlite3` for the
start script and debugging.

**D7. One Go version across all apps**, bumped by template release.
*Why:* the audit found four different versions.

**D8. `/healthz` touches the database and returns `ok <commit>`; production
refuses `unknown`/`-dirty` commits; deploys refuse a dirty tree.**
*Why:* a deploy is proven only when the running app reports the deployed
commit. Taken from hammerfall.

**D9. Migrations run inside the app at startup** (`PRAGMA user_version`), not
in the start script. *Why:* one less moving part.

**D10. Scale to zero by default; one machine per app.** The BatterySense
website keeps one machine running (public face; two was unnecessary).

## Backups

**D11. Litestream v0.5 `url:` format only; `LITESTREAM_*` credential names;
pinned, checksum-verified install.**
*Why:* two config formats were in use; hammerfall showed the confusion from
sharing `AWS_*` names with an app's own bucket.

**D12. One Tigris bucket and key per app.**
*Why:* Tigris keys are scoped per bucket; a shared bucket let any app's key
read every app's backups. (Confirm multi-bucket read-only keys for the nightly
check. *Answered, December 2026: yes, within one Tigris organisation; see the
roadmap's open questions.*)

**D13. Fail closed on restore.** No replica → start empty; replica exists but
restore fails → refuse to start. Per-app opt-out for rebuildable data.
*Why:* serving an empty database forks the data's history; unacceptable for
audit data (HIES complaints).

**D14. A nightly restore-and-integrity check for every app** is the proof that
backups work.

**D37. Apps with a database write a heartbeat, and the nightly check wakes them
first.** The template's heartbeat is one row, written when the app starts and
every hour while it runs. The nightly check requests each app's `/healthz`, waits
3 minutes, then reads the backups; the recommended `backup_max_age` is about `2h`.
*Why:* a backup that has stopped looks exactly like an app nobody uses, so it
passed every night. With a fresh write expected just before the check, an old
backup is a broken one and the run fails by itself. The cost is one wake per app
per night.

## Access

**D15. Three access modes: `public`, `sso` (default for private), `tailnet`
(deferred).** *Why:* `sso` keeps scale-to-zero and needs no Tailscale client
for partners; `tailnet` forces always-on and its only user is being retired.

**D16. `sso` = Cloudflare Access, verified in the app.** BatterySense: anyone
at `@batterysense.co.uk` by emailed code (MXroute forwarders to partners'
Gmail) plus the owner's GitHub login. *Why:* no identity provider to run; the
business controls the identities; offboarding is disabling an address.

**D17. Same-origin check on every state-changing request**, in shared
middleware.

**D18. SSE keep-alive every 30s from the stream's own loop**, in one helper
all streams must use. *Why:* Cloudflare closes connections silent for ~100s.

## DNS

**D19. All DNS on Cloudflare; one login, one account per namespace.**
Transfer registrations from Namecheap whenever convenient (free for .uk).

**D20. First-level hostnames only; proxied CNAMEs to `*.fly.dev`; SSL Full
(strict); mail and ACME records DNS-only.** *Why:* the free certificate
doesn't cover two-level wildcards.

## Credentials and CI

**D21. The broker is the single place that grants credentials, and that is all
it does** (D31). It identifies CI by GitHub OIDC, and agents by Tailscale
identity later; issues short-lived narrow credentials; logs every grant; and is
never in the data path.
*Reworded 2026-12-16 (D31). Superseded wording:* "The broker is the single place
that grants credentials (CI via GitHub OIDC, agents via Tailscale identity
later), issuing short-lived narrow credentials, logging every grant, never in
the data path." Also superseded: the "ensure" step that design §11 described,
in which the broker created resources itself.
*Amended 2026-12-16 (D36):* "that is all it does" has one exception: for Tigris
backup buckets the broker also creates the bucket and its key. That key is narrow
(one bucket) but not short-lived: the app keeps it as a Fly secret.

**D22. No GitHub environments.** *Why:* they need a paid plan for private
repos, and branch-only secrets are weaker than the broker's checks anyway
(any branch can edit a workflow file; `job_workflow_ref` can't be faked).
*Corrected 2026-12-17:* `job_workflow_ref` is enough only when the workflow's
commit is checked too, because a tag can be moved, and no app code runs in the
deploy job (design [§10](design.md#10-deploys) and
[§11](design.md#11-the-broker-later)).

**D23. Deploys via Fly's remote builder; shared workflow called at a tag,
never `@main`.**

**D24. Workflows and the broker never delete data automatically.** Preview
teardown is the only automatic deletion, and only in the previews org.
*Reworded 2026-12-16 (D31, D33). Superseded wording of the first sentence:* "The
broker only creates resources; it never deletes data."
*Amended 2026-12-16 (D36):* the broker creates no resources except Tigris backup
buckets and their keys. It deletes expired keys it created, which revokes a
credential and deletes no data. *Superseded wording:* "The broker no longer
creates resources either."

**D25. Home deploys (later) push over the tailnet**, to a deploy agent that
verifies the GitHub OIDC token itself. The broker issues the Tailscale key; the
workflow does the rest. The deploy agent's secrets come from `provision`, not
from the broker.
*Supersedes an earlier lean towards pull-based home deploys:* one deploy model
for both targets.
*Reworded 2026-12-16 (D31, D35). Superseded wording of the first sentence:*
"Home deploys (later) push over the tailnet through the broker, to a deploy
agent that verifies the GitHub OIDC token itself."

**D26. BatterySense may depend on the home setup.** The owner accepts this.
(Production apps on Fly keep running regardless; only deploys and agents
depend on home.)

**D28. autoship-platform is public.** *Why:* the batterysense organisation's
repos must call its reusable workflows, and a private repo's reusable workflows
can only be called from repos of the same owner; the called workflow must also
check out this repo's files with the caller's token. It already may hold no
secrets.

**D29. The broker runs in its own Fly org.** *Why:* a holder of an org token can
redeploy every app in that org and read its secrets.

**D30. The broker's `registry.yaml` decides grants; `namespaces.yaml` is the
reference for everything else.** The broker does not read `namespaces.yaml`.
*Why:* what may be granted is then changed only by a reviewed change in the
broker's own repo, not by an edit to this one.

**D31. The broker only issues credentials.** It verifies the GitHub OIDC token,
applies its registry's rules, returns short-lived narrow credentials and logs
every grant. The only provider API calls it makes create credentials: Fly tokens
and per-job Cloudflare tokens. It never creates, changes or deletes resources,
**with one exception (D36):** for Tigris backup buckets only, it creates the
bucket, the app's key and the key's policy as part of issuing the app's backup
credential, and deletes expired keys it created. *Decided 2026-12-16.*
*Amended 2026-12-16 (D36). Superseded wording:* "The only provider API calls it
makes create credentials: Fly tokens, per-job Cloudflare tokens, possibly Tigris
keys. It never creates, changes or deletes resources."
*Why:* one simple model, like GCP Workload Identity in StackRamp: one place hands
out credentials, stays tiny, and never acts on resources; the shared workflows do
all the work. A broker is needed at all because neither Fly nor Cloudflare's API
accepts GitHub's OIDC tokens (checked by the owner, December 2026; design §11).
It stays stricter than StackRamp, which trusts any repo of the owner, on any
branch, with a project-wide admin service account.

**D32. Two workflows with different privileges.** *Decided 2026-12-16.*

- `deploy.yml` runs on every push to `main` and gets only a Fly deploy token for
  its one app (about 15 minutes). It first does a read-only check that the app
  exists, and if not fails with "run provision". It handles no secret values.
- `provision.yml` runs when `autoship.yaml` changes on `main`, or by hand
  (`workflow_dispatch`) from `main`. It gets the broader credentials: a
  short-lived Fly org token; a Cloudflare token limited to the app's zone, with
  DNS and Access permissions, made per job by a token whose only permission is
  creating tokens; the app's own Litestream key, for the backup bucket the broker
  made (D36); and later Tailscale keys.
- For each kind of request the broker checks `job_workflow_ref` against the right
  workflow file at an approved tag. Its registry says which repos may provision
  as well as deploy. One concurrency group per app.
- The endpoints are `POST /v1/tokens/deploy` and `POST /v1/tokens/provision`.
  Broker v0 builds only the first.

*Why:* the path used on every push stays narrow (one app's deploy token, no
secret values), and the broader credentials exist only during the rarer provision
runs. The price, which the owner accepted: while it runs, the provision job could
redeploy every app in its namespace (design §15).
*Amended 2026-12-16 (D36). Superseded wording in the list of what `provision.yml`
gets:* "a Tigris credential to create the app's bucket and key".

**D33. Provisioning is an idempotent script with no state file.** *Decided
2026-12-16.* Every resource name is derived from `autoship.yaml` (the table is in
[design §10](design.md#resource-names)), and references are resolved by lookup.
Each step is "get, and create if missing", never "create and ignore the error".
For the backup bucket and its key, "create" means asking the broker, which makes
both (D36). Only the DNS record's target and the Access policy are compared and
updated; everything else is created once. It never deletes anything.
*Why:* with names that can always be worked out again there is no state to store,
lock or lose, and a run that fails halfway is fixed by running it again.
*Amended 2026-12-16 (D36):* the sentence about the backup bucket and its key is
new; before it, provision's own script created them like everything else. What
happens to a key lost halfway is [open](roadmap.md#open-questions).

**D34. Terraform/OpenTofu only for the foundation of each namespace:** Cloudflare
zones, mail records and Access policies, Tailscale tags and ACLs, and GitHub org
settings. Kept in this repo, run by hand by the owner, state in a Tigris bucket,
no secrets in state. Not used for per-app resources. Revisit if provisioning
grows to many resource types with references between them, or if automatic
clean-up is wanted. *Decided 2026-12-16.*
*Why:* Fly's Terraform provider was archived in March 2024 and is unsupported,
and Tigris's provider manages buckets only (keys are made with the `tigris` CLI),
so Terraform could not cover an app's resources (checked by the owner, December
2026).

**D35. How secrets reach apps.** *Decided 2026-12-16.* App secrets the owner
supplies are set once as Fly secrets, by hand and later by a manual "set secret"
workflow, so deploys never carry secret values. The broker creates the app's
Tigris bucket and Litestream key and returns the key to `provision` (D36); the
job sets it as `LITESTREAM_*` Fly secrets (D11's names; not `fly storage create`,
which sets `AWS_*`). The value passes through the job once, masked. The full flow
is in [design §15](design.md#how-secrets-reach-apps).
*Superseded by this:* the earlier rule in design §11 and §12 that secrets never
pass through GitHub, because the broker set them itself.
*Why:* Fly secrets persist across deploys, so the frequent job needs none of
them; and since the broker does not act on Fly apps (D31), the job has to store the
key. The owner accepted that the provision job sees each app's bucket key once.
*Amended 2026-12-16 (D36). Superseded wording of the decision:* "`provision`
creates the app's Tigris bucket and key with the `tigris` CLI, gives the key the
Editor role on that bucket only, and sets it as `LITESTREAM_*` Fly secrets (D11's
names; not `fly storage create`, which sets `AWS_*`). These values pass through
the job once, masked." *Superseded wording of the reason:* "since the broker no
longer acts on resources (D31), the job that makes a key has to be the one that
stores it."

**D36. The broker's own Tigris key owns every backup bucket.** (Amends D31 and
D35.) *Decided 2026-12-16.*

- The broker holds one ordinary (standard-scope) Tigris key per namespace, never
  an Admin key.
- During `provision`, the broker uses that key to create the app's backup bucket
  (`autoship-<namespace>-<name>`) and the app's Litestream key, attaches a policy
  giving the Litestream key read/write on that bucket only, and returns the
  Litestream key to the job. The job sets it as `LITESTREAM_*` Fly secrets.
- Litestream keys are created with no default operations (as `tigris-boto3-ext`
  does), so they can only do what their bucket policy allows: they can't create
  buckets or keys.
- The nightly restore check gets a read-only key across the backup buckets (of one
  namespace, see below), created per run by the broker with a
  `DateLessThan aws:CurrentTime` deadline (about 1 hour).
- A background job in the broker deletes expired keys it created. This revokes
  credentials; it doesn't delete data (D24 holds).
- Rotating a Litestream key is done by the broker, which can because it owns the
  bucket.

*Why:* in Tigris, the key that creates a bucket owns it. A standard key can only
manage buckets, keys and policies it created itself, and can't grant access to
buckets it doesn't own. Organisation Admins can manage everything. So if throwaway
job keys created buckets, later management (nightly read keys, rotation) would
need an Admin key in the broker, and an Admin key can create other Admin keys and
read every backup. Making the broker's long-lived standard key the owner avoids
Admin entirely.

*Tested by the owner on 16 December 2026* (his script `tigris_iam_test.py`, which
is not in this repo), with an Admin key and with a standard key with no bucket
roles:

- a key created through the IAM API can create buckets, keys and policies, and
  child keys inherit that standard scope;
- a key is refused a policy for a bucket it doesn't own ("Member users are not
  allowed to create policies for buckets they do not own");
- a `DateLessThan aws:CurrentTime` policy works before the deadline and is refused
  after it;
- after the creating key is deleted, the bucket and the keys and policies already
  granted keep working, but a standard key can no longer see or manage them: only
  an Admin can.

*Consequences:*

- An exception to D31: for Tigris backup buckets only, the broker creates the
  bucket and the key as part of issuing the app's backup credential, because
  Tigris ties management rights to the creating key. Everything else stays "the
  broker issues tokens, workflows do the work".
- The broker must refuse a bucket its key does not own (a stranger's, or one made
  with another key) with a clear message, which `provision` shows.
- One nightly key covers one namespace, so a run that covers both needs two. A key
  works within
  [one Tigris organisation](https://www.tigrisdata.com/docs/buckets/sharing.md),
  and its policy must
  [name every bucket](https://www.tigrisdata.com/docs/iam/manage-access-key.md)
  (both documented).
- The broker's Tigris key is as sensitive as its Fly org tokens, and is a Fly
  secret only. The aim is to rotate it together with them. **How is open:** by the
  test above, a plain swap (new key, then delete the old one) would leave the
  broker unable to issue nightly keys or rotate Litestream keys for every existing
  bucket, though running apps would keep replicating.
- The broker does not exist until roadmap step 10, and step 7 comes first. So the
  `personal` broker key is made by hand at step 7 and used by hand to create the
  new buckets of the existing apps (acca, investment tracker), so that it owns
  them. The broker gets the same key later. An app that moves once the broker can
  create buckets gets its bucket through the broker.
- Until the broker issues the nightly key, the check uses the read-only key made
  by hand ([README](../README.md#what-the-owner-sets-up)).

*Still to verify:*

- before roadmap step 7 creates the first bucket: how the broker's own key can be
  rotated without losing control of the buckets it owns, for example whether an
  Admin, by hand, or the old key can hand them to the new key;
- when the broker is built: creating a key with no default operations through the
  API (what `tigris-boto3-ext` sends), and that such a key with a bucket policy can
  run Litestream but can't create buckets or keys;
- when the broker is built: that a policy granting read on several buckets at once
  works for the nightly key.

The questions this leaves open are in the [roadmap](roadmap.md#open-questions).

## Retired

**D27. hammerfall is being stopped**: final restore to the NAS, delete the Fly
app, remove its tailnet node, revoke its OpenRouter key.
