# Roadmap

Each step is useful on its own. Items under "Deferred" have a trigger: build
them when the trigger happens, not before.

## Done

- Design (this repo's docs).
- Audit of existing apps ([audit-2026-12.md](audit-2026-12.md)).
- `autoship-template` v0: written but not yet compiled (`make setup` and a
  first build needed on a machine with network).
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
7. **Move acca and the investment tracker onto the template** (the two
   remaining Litestream apps): one bucket and key each, `LITESTREAM_*`
   secrets, fail-closed restore. This proves the template.
8. **Shared deploy workflow** (`deploy.yml`, reusable, tagged `v1`): validate
   config, generated-files check, vet, test, deploy, verify `/healthz` commit.
   v0 credential: a per-app deploy token as a repo secret, *replaced in step 10*.
   *Built at v0, not tagged, and not yet run for real. This repo is already
   public (D28); apps can call it once the owner tags `v1`.*
   It only deploys, on every push to `main`, and carries no secret values (D32).
   *Still to build, with step 10 or 11:* a first, read-only check that the app
   exists, which otherwise fails with "run provision".
9. **Nightly restore check** for every app. *Built, not tagged. Before its first
   run it needs the read-only key and its two secrets (see the README).*
10. **Broker v0**: deploy tokens only. `POST /v1/tokens/deploy` swaps a GitHub
    OIDC token (checks in design §11) for a short-lived deploy token for one app.
    It issues credentials and does nothing else (D31). Remove the repo secrets.
11. **Provisioning**: the shared workflow `provision.yml` (D32, D33) and the
    broker's `POST /v1/tokens/provision`. It replaces the manual first-deploy
    set-up. Needs answers to the first two open questions below.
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
was tried.

- **How does `provision` get a short-lived Tigris credential?** Tigris keys may
  not expire on their own.
  - *First option to check:* Tigris's
    [temporary credentials](https://www.tigrisdata.com/docs/iam/temporary-credentials.md)
    (STS). Research W-2 found that they last 15 minutes to 36 hours, cover one
    bucket of the issuing key's organisation and never exceed the issuing key.
    The same page also says they "cannot list or create buckets, call the IAM
    API" (documented), so by themselves they would not create the bucket and key.
  - *Second option:* the broker creates a key per job and revokes it afterwards.
    Revoking a credential is not deleting data, but the broker repo's `AGENTS.md`
    says "the broker never deletes anything": this option needs the owner to
    reword that rule.
- **Does Fly let the broker issue a short-lived org token from its long-lived
  one?** Not known. Research W-2 found that `flyctl tokens create deploy` refuses
  an org token:
  ["tokens can't be used to create other tokens"](https://community.fly.io/t/fly-tokens-cannot-create-new-tokens/26015)
  (Fly staff, September 2025).
- **What if a bucket name is already taken by a stranger?** Confirmed from
  Tigris's [naming rules](https://www.tigrisdata.com/docs/buckets/bucket-rules.md)
  (documented): bucket names are unique across all of Tigris, so
  `autoship-<namespace>-<name>` may belong to someone else. Provision must then
  stop with a clear message and never use that bucket. Open: what such an app's
  bucket is called instead, and how the naming limits are enforced: an app with a
  database can have a name of at most 25 characters
  ([design §10](design.md#resource-names)).
- **How is the Cloudflare token that creates tokens kept in check?** Confirmed
  from [Cloudflare's docs](https://developers.cloudflare.com/fundamentals/api/how-to/create-via-api/)
  (documented): one that belongs to a user "can create tokens with access to any
  of a user's resources", which makes it the broker's most powerful credential
  (design §15). Not confirmed: whether a token that belongs to one account is
  limited to that account's permissions, which would keep the namespaces apart.
- **Will Fly support GitHub OIDC?** Not today (design §11). If it ever does,
  deploy tokens can come from Fly directly and broker v0 becomes unnecessary.

Others:

- *Answered, December 2026:* do Tigris keys support read-only access across
  several buckets? Yes, within one Tigris organisation, with
  [every bucket named](https://www.tigrisdata.com/docs/iam/manage-access-key.md)
  (research W-2; documented, not tried on an account). One read-only key across
  `personal` and `batterysense` is not possible, so the backups of the second
  organisation need an answer of their own.
- Personal GitHub org: only for symmetry now (runner and plan reasons fell
  away). Create it or not?
- Which mailbox receives BatterySense enquiries?
