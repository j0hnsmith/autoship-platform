# Working in autoship-platform

Read `docs/design.md` and `docs/decisions.md` before proposing or building
anything. Decisions in `docs/decisions.md` stand unless the human changes
them; if a task seems to need a different decision, raise it rather than
working around it.

Build in the order in `docs/roadmap.md`. Items under "Deferred" are deferred
on purpose: don't build them until their trigger has happened.

`make` lists the commands. Run `make test` before finishing a change.

Hard rules:

- Nothing in this repo may hold a secret. The `namespaces` registry holds
  names and IDs only.
- Shared workflows are released as tags (`v1`, `v1.2`, ...). Apps call a tag,
  never `@main`. A change that would break existing callers needs a new major
  tag.
- Never delete backups, buckets or volumes automatically. Removing backups is
  the human's decision.
- Agents never deploy to production, push to `main`, or hold Fly, GitHub,
  Cloudflare or Tigris credentials.
