# autoship-platform

autoship is a small, Heroku-ish platform for deploying many small personal and
BatterySense apps to Fly.io (and, later, a Docker host at home) with
consistent defaults: one container per app, SQLite on a volume, continuous
Litestream backups, and a shared deploy workflow. Improvements are made once
and picked up by every app.

It is the deploy half of a bigger aim: being able to tell an agent what is
wanted and have the how happen, inside rules enforced in code.

This repo will hold the shared GitHub workflows, the config schema, the
`namespaces` registry and, later, the broker. **Right now it holds only the
design.**

| Doc | What |
| --- | --- |
| [docs/design.md](docs/design.md) | The design: components, conventions, deploys, backups, access, credentials. |
| [docs/decisions.md](docs/decisions.md) | Decisions made so far, each with its reason. |
| [docs/roadmap.md](docs/roadmap.md) | What to build, in what order, and what is deferred until a trigger. |
| [docs/audit-2026-12.md](docs/audit-2026-12.md) | How the existing Fly apps differ, and what the template took from each. |

Apps start from [`autoship-template`](../autoship-template).
