# Roadmap

Each step is useful on its own. Items under "Deferred" have a trigger: build
them when the trigger happens, not before.

## Done

- Design (this repo's docs).
- Audit of existing apps ([audit-2026-12.md](audit-2026-12.md)).
- `autoship-template` v1: compiled, tested and tagged `v1` (2026-12-16). Its
  container image has not been built or run, and no real deploy has been done.
- Investment tracker backups proven by restore (2026-12-15).

## Now (manual, owner)

1. Rotate the shared Tigris key (it was in three local files in plain text).
   New key first, update Fly secrets, see `replica sync`, then revoke.
2. Retire hammerfall (see decisions D27).
3. Move DNS to Cloudflare: one login, accounts `personal` and `batterysense`.
   Recreate MXroute records (MX, SPF, DKIM, DMARC) before switching
   nameservers. Zone-scoped API tokens. *Started.*
4. Create the `batterysense` GitHub org and Fly org; move the website.
   *GitHub organisation `BatterySense` created (2026-12-15).*
5. Start the `namespaces` registry in this repo. *Started: the format is in
   place (`namespaces.yaml`), the IDs are still to be filled in.*

## Next (build)

6. **Template v1**: `make setup`, first build, fix whatever the uncompiled v0
   got wrong (datastar-go API, Datastar attribute names). Tag `v1`.
   *Done, 2026-12-16. The template's README lists what is still unproven.*
7. **Move acca and the investment tracker onto the template** (the two
   remaining Litestream apps): one bucket and key each, `LITESTREAM_*`
   secrets, fail-closed restore. This proves the template.
   The broker doesn't exist yet, so first make the `personal` broker key by hand
   (an ordinary standard key, never Admin) and use it by hand to create the new
   buckets and their keys, so that it owns them; the broker gets the same key
   later (D36). *Before the first bucket:* settle how that key is rotated (open
   questions below).
8. **Shared deploy workflow** (`deploy.yml`, reusable, tagged `v1`): validate
   config, generated-files check, vet, test, deploy, verify `/healthz` commit.
   v0 credential: a per-app deploy token as a repo secret, *replaced in step 10*.
   *Built at v0, not tagged, and not yet run for real. This repo is already
   public (D28); apps can call it once the owner tags `v1`.*
   It only deploys, on every push to `main`, and carries no secret values (D32).
   *Still to build, with step 10 or 11:* a first, read-only check that the app
   exists, which otherwise fails with "run provision".
9. **Nightly restore check** for every app. *Built, not tagged. Before its first
   run it needs the read-only key and its two secrets (see the README). That key
   is made by hand until the broker issues one per run (D36).*
10. **Broker v0**: deploy tokens only. `POST /v1/tokens/deploy` swaps a GitHub
    OIDC token (checks in design §11) for a short-lived deploy token for one app.
    It issues credentials and does nothing else (D31). Remove the repo secrets.
11. **Provisioning**: the shared workflow `provision.yml` (D32, D33) and the
    broker's `POST /v1/tokens/provision`. The broker makes the app's backup bucket
    and Litestream key itself (D36). It replaces the manual first-deploy set-up.
    Waits for an answer on the Fly org token (open questions below).
12. **Complaints log** (BatterySense, `sso`): first new app on the platform.
    Cloudflare Access with emailed codes; MXroute forwarders for partners.

## Then (beyond the deploy side)

13. Store v0 (markdown + index + write service), email MCP server (drafts
    only, no SMTP), Claude Code in a VM as the front door.
14. First standing agent: BatterySense enquiry response preparation.

## Deferred, with triggers

| Item | Trigger |
| --- | --- |
| Terraform/OpenTofu foundation per namespace (D34): Cloudflare zones, mail records and Access policies, Tailscale tags and ACLs, GitHub org settings | The manual setup is done for the second namespace |
| GitHub App for repo creation | Agents need to create repos without the owner |
| `fly.toml` generated from `autoship.yaml` | ~8–10 apps with near-identical `fly.toml` |
| PR previews + scrub pipeline + preview-seed bucket | A change that needs reviewing on a running copy before merge |
| `tailnet` access mode | An app that must not be on the internet or must reach home |
| Background jobs pattern (Fly scheduled machines / cron wake-up) | An app needs work done while nobody is using it |
| Home target + deploy agent | Several things need to run at home as services |
| Just-in-time self-hosted runners | Hosted-runner build time actually gets in the way |
| Token rotation automation | More than a handful of long-lived tokens remain outside the broker |
| Status dashboard | Too many apps to check by hand |

## Open questions

For provisioning and the broker. The Tigris, Fly and Cloudflare pages linked here
were read in December 2026; "documented" means that the page says so, not that it
was tried. "Tested by the owner" means his Tigris test of 16 December 2026 (D36).

- **How is the broker's own Tigris key rotated?** The aim is to rotate it with the
  Fly org tokens. But once the key that created a bucket is deleted, no standard
  key can manage that bucket, only an Admin (tested by the owner, D36). A plain
  swap would leave the broker unable to issue nightly keys or rotate Litestream
  keys for every existing bucket; running apps would keep replicating. To find
  out, for example: can an Admin, by hand, or the old key hand the buckets to the
  new key? *Needed before step 7 creates the first bucket.*
- **Does Fly let the broker issue a short-lived org token from its long-lived
  one?** Not known. Research W-2 found that `flyctl tokens create deploy` refuses
  an org token:
  ["tokens can't be used to create other tokens"](https://community.fly.io/t/fly-tokens-cannot-create-new-tokens/26015)
  (Fly staff, September 2025). *Needed for step 11.*
- **What happens to a Litestream key that is lost or replaced?** A key's secret can
  be read only when the key is made. If a provision run dies after the broker
  returned the key but before the Fly secret was set, the next run needs a new key,
  and the lost one, which still works, should be revoked. The broker deletes
  expired keys (D36); whether it also revokes replaced Litestream keys is open.
  *To settle with step 11.*
- **How does the nightly check ask the broker for its key?** The check runs in this
  repo on a schedule, and the broker's checks (design §11) allow only `deploy.yml`
  on `push` and `provision.yml` on `push` or `workflow_dispatch`. So it needs its
  own kind of request: the endpoint's name and its checks are open. *Needed before
  the broker can issue that key, which no step above includes yet.* Until then the
  key made by hand does the job (README).
- **Should a copy of the backups be kept where the broker cannot reach it?** For
  each namespace the broker will hold both a Fly org token and the key that owns
  every backup bucket, so someone who took it over could destroy an app's live data
  and its backups (design §15). *Needed before the broker is given the Tigris key,
  with step 11.*
- **What if a bucket name is already taken by a stranger?** Confirmed from
  Tigris's [naming rules](https://www.tigrisdata.com/docs/buckets/bucket-rules.md)
  (documented): bucket names are unique across all of Tigris, so
  `autoship-<namespace>-<name>` may belong to someone else. The broker must then
  refuse with a clear message, which provision shows, and never use that bucket;
  the same goes for a bucket made with another key (D36). Open: what such an app's
  bucket is called instead, and how the bucket-name limits are enforced
  ([design §10](design.md#resource-names)).
- **How is the Cloudflare token that creates tokens kept in check?** Confirmed
  from [Cloudflare's docs](https://developers.cloudflare.com/fundamentals/api/how-to/create-via-api/)
  (documented): one that belongs to a user "can create tokens with access to any
  of a user's resources", which makes it one of the broker's most powerful
  credentials (design §15). Not confirmed: whether a token that belongs to one
  account is limited to that account's permissions, which would keep the namespaces
  apart.
- **Will Fly support GitHub OIDC?** Not today (design §11). If it ever does,
  deploy tokens can come from Fly directly and broker v0 becomes unnecessary.

Others:

- *Answered, December 2026:* how does `provision` get a short-lived Tigris
  credential? It doesn't need one: the broker creates the bucket and the key with
  its own long-lived key, and provision gets only the app's Litestream key (D36).
  The two options considered before:
  - Tigris's
    [temporary credentials](https://www.tigrisdata.com/docs/iam/temporary-credentials.md)
    (STS) last 15 minutes to 36 hours and cover one bucket, but they "cannot list or
    create buckets, call the IAM API" (documented).
  - A key made per job and revoked afterwards would leave each bucket owned by a
    deleted key, so manageable only by an Admin (D36).

  The broker repo's `AGENTS.md` still says "the broker never deletes anything". That
  has to be reworded there, because the broker deletes expired keys it created (D36).
- *Answered, December 2026:* do Tigris keys support read-only access across
  several buckets? Yes, within one Tigris organisation, with
  [every bucket named](https://www.tigrisdata.com/docs/iam/manage-access-key.md)
  (research W-2; documented, not tried on an account). One read-only key across
  `personal` and `batterysense` is not possible, so each namespace gets its own.
  D36 settles how: the broker creates one per run and namespace, with a deadline of
  about an hour. Still to verify: that one policy covering several buckets works.
- Personal GitHub org: only for symmetry now (runner and plan reasons fell
  away). Create it or not?
- Which mailbox receives BatterySense enquiries?
