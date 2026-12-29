# Contributing to Docket

Thanks for wanting to contribute! Docket is community-built free software — issues, pull requests, docs fixes, and bug reports are all welcome.

---

## Getting started

**Requirements:** Go 1.25+, Node.js 22+, Docker (for Postgres and the store integration tests).

```bash
# Start dependencies (Postgres + Mailpit)
make docker-up

# Build frontend assets
npm ci
make assets

# Run the app
go run ./cmd/serve
```

Docket reads its settings from `.env`; copy `.env.example` and fill in `JWT_SECRET` and `SEED_PASSWORD`. On first start it creates an org and the user `admin` with that password.

`make demo` runs Docket on sample data in a separate database. See [Sample data](docs/sample-data.md).

---

## Before you open a pull request

Run the full checklist — CI enforces it, but locally is faster:

```bash
go vet ./...        # zero warnings
go build ./...      # clean compile
make test           # full suite (store tests need Docker)
make test-short     # fast inner loop — skips store integration tests
make css            # rebuild Tailwind if you touched templates
```

Conventions:

- **Branches**: `feat/<short-description>`, `fix/<short-description>`, `chore/<short-description>`, branched off `main`.
- **Commits**: [Conventional Commits](https://www.conventionalcommits.org/) — `feat:`, `fix:`, `chore:`, `docs:`, `refactor:`. Breaking changes use `feat!:` or a `BREAKING CHANGE:` footer.
- **PRs** target `main` and are squash-merged.
- New store methods must filter by `org_id` — no exceptions. New entities get full CRUD in both UI and API.
- Add tests for new pure logic (model methods, helpers, template functions).
- Update `CHANGELOG.md` under `[Unreleased]` for user-visible changes.
- Update `docs/` in the same change. See [Documentation](#documentation).
- Add the new scenario to the sample data (`internal/demo`) when a feature adds a state worth testing.

Architecture ground rules (server-side rendered, HTMX-first, no ORM, no JS frameworks) are non-negotiable — if a change fights them, open an issue to discuss before writing code.

---

## Documentation

`docs/` describes what Docket does: what users can do, how the API works and what each function does. It describes the current release.

**What goes in**

- What it does, how to use it, defaults, limits, and what happens at the edges: empty, closed, not allowed, not found.
- Facts checked against the code. Settings, endpoints, field names, keys and messages are copied exactly.
- Nothing about why it was built, how it was decided, what was considered or what is planned. That belongs in the issue or pull request. What changed belongs in `CHANGELOG.md`.

**How a page is built**

1. The first sentence says what the thing is or does. No introduction to the page.
2. A short example: a command, a request with its response, or the steps in the app.
3. A table for settings, fields and keys: name, default, notes.
4. The behaviour, one fact per sentence.

**How it is written**

- Present tense and short sentences. "Closing a sprint returns unfinished tickets to the backlog."
- Name the button, page or field as it is written in the app, in bold.
- State limits as numbers: "at most 200 characters", not "a reasonable length".
- Give a reason only when the reader has to act on it: "Back up first: this deletes the column."
- One topic per page. Link to another page instead of repeating it.
- Leave out words that carry no information: simply, just, easily, powerful, seamless, robust, comprehensive, "it is worth noting", "in order to".
- No summary at the end, no rhetorical questions, no emoji.

| Instead of | Write |
|---|---|
| Epics are a powerful way to organise larger pieces of work, making it easy to see progress at a glance. | An epic groups tickets and shows how many of them are done. A ticket is in at most one epic. |
| We decided that points should be locked during a sprint, since changing them would skew the burndown. | Points are locked while the ticket is in the active sprint. They can still be changed in the **Backlog**, after a warning, and the change is recorded on the ticket. |

---

## Contributor License Agreement

Docket is dual-licensed: the community edition is AGPL-3.0 forever, and the project also offers commercial licenses (see [COMMERCIAL.md](COMMERCIAL.md)). To make that legally possible, we ask every contributor to agree to a lightweight CLA before their first pull request is merged.

By submitting a contribution to this repository you agree that:

1. You are the author of the contribution (or otherwise have the right to submit it), and you license it to the Docket maintainers under the AGPL-3.0 **and** grant the maintainers a perpetual, worldwide, non-exclusive, royalty-free right to license the contribution under other terms, including commercial licenses.
2. You retain full copyright to your contribution and remain free to use it for any purpose, under any license, anywhere else.
3. The community edition containing your contribution will always remain available under the AGPL-3.0 — this grant is irrevocable in that direction too.

Signal agreement by adding a `Signed-off-by: Your Name <email>` trailer to your commits (`git commit -s`). A CLA bot may be added later; sign-offs made before that count.

If your employer owns your work, make sure you are allowed to contribute under these terms.

---

## Reporting security issues

Please do **not** open public issues for security vulnerabilities. Report them privately via GitHub's security advisory feature ("Report a vulnerability" on the repo's Security tab).

---

## Questions

Open a GitHub issue or discussion. We are reasonable people.
