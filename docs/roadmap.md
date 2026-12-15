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
9. **Nightly restore check** for every app. *Built, not tagged. Before its first
   run it needs the read-only key and its two secrets (see the README).*
10. **Broker v0**: one job only — swap a GitHub OIDC token (checks in design
    §11) for a short-lived deploy token for one app. Remove the repo secrets.
11. **Complaints log** (BatterySense, `sso`): first new app on the platform.
    Cloudflare Access with emailed codes; MXroute forwarders for partners.

## Then (beyond the deploy side)

12. Store v0 (markdown + index + write service), email MCP server (drafts
    only, no SMTP), Claude Code in a VM as the front door.
13. First standing agent: BatterySense enquiry response preparation.

## Deferred, with triggers

| Item | Trigger |
| --- | --- |
| Broker "ensure" step (provisioning) | First-deploy setup done by hand a third time |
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

- Read-only Tigris keys across several buckets (for the nightly check): Tigris
  documents them, with every bucket named in the key's policy and only within
  one Tigris organisation. Still to be confirmed on the owner's account. The
  backups of the second organisation need an answer of their own.
- Personal GitHub org: only for symmetry now (runner and plan reasons fell
  away). Create it or not?
- Which mailbox receives BatterySense enquiries?
