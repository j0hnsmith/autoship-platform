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

**D22. No GitHub environments.** *Why:* they need a paid plan for private
repos, and branch-only secrets are weaker than the broker's checks anyway
(any branch can edit a workflow file; `job_workflow_ref` can't be faked).

**D23. Deploys via Fly's remote builder; shared workflow called at a tag,
never `@main`.**

**D24. Workflows and the broker never delete data automatically.** Preview
teardown is the only automatic deletion, and only in the previews org.
*Reworded 2026-12-16 (D31, D33). Superseded wording of the first sentence:* "The
broker only creates resources; it never deletes data." The broker no longer
creates resources either.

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
every grant. The only provider API calls it makes create credentials: Fly tokens,
per-job Cloudflare tokens, possibly Tigris keys. It never creates, changes or
deletes resources. *Decided 2026-12-16.*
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
  creating tokens; a Tigris credential to create the app's bucket and key; and
  later Tailscale keys.
- For each kind of request the broker checks `job_workflow_ref` against the right
  workflow file at an approved tag. Its registry says which repos may provision
  as well as deploy. One concurrency group per app.
- The endpoints are `POST /v1/tokens/deploy` and `POST /v1/tokens/provision`.
  Broker v0 builds only the first.

*Why:* the path used on every push stays narrow (one app's deploy token, no
secret values), and the broader credentials exist only during the rarer provision
runs. The price, which the owner accepted: while it runs, the provision job could
redeploy every app in its namespace (design §15).

**D33. Provisioning is an idempotent script with no state file.** *Decided
2026-12-16.* Every resource name is derived from `autoship.yaml` (the table is in
[design §10](design.md#resource-names)), and references are resolved by lookup.
Each step is "get, and create if missing", never "create and ignore the error".
Only the DNS record's target and the Access policy are compared and updated;
everything else is created once. It never deletes anything.
*Why:* with names that can always be worked out again there is no state to store,
lock or lose, and a run that fails halfway is fixed by running it again.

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
workflow, so deploys never carry secret values. `provision` creates the
app's Tigris bucket and key with the `tigris` CLI, gives the key the Editor role
on that bucket only, and sets it as `LITESTREAM_*` Fly secrets (D11's names; not
`fly storage create`, which sets `AWS_*`). These values pass through the job
once, masked. The full flow is in
[design §15](design.md#how-secrets-reach-apps).
*Superseded by this:* the earlier rule in design §11 and §12 that secrets never
pass through GitHub, because the broker set them itself.
*Why:* Fly secrets persist across deploys, so the frequent job needs none of
them; and since the broker no longer acts on resources (D31), the job that makes
a key has to be the one that stores it. The owner accepted that the provision job
sees each app's bucket key once.

## Retired

**D27. hammerfall is being stopped**: final restore to the NAS, delete the Fly
app, remove its tailnet node, revoke its OpenRouter key.
