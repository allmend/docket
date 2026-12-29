# Sample data

`docket seed-demo` fills an empty database with sample data: one org with four workspaces, six members, 68 tickets and 6 epics. The content is the same every time; dates are relative to the day it runs.

```bash
make docker-up
make demo
```

`make demo` creates the database `docket_demo`, fills it and starts Docket on `http://localhost:8081`. An existing `docket_demo` is deleted first. The `docket` database is not touched.

Sign in as `admin` with the password `docket-demo-data`. Set `DEMO_PASSWORD` to use another: `make demo DEMO_PASSWORD=...`.

## The command

```bash
docket seed-demo
```

Applies the migrations, creates the data and exits. It reads the same settings as the server.

| Variable | Notes |
|---|---|
| `DATABASE_URL` | The database to fill |
| `JWT_SECRET` | Required, as for the server |
| `SEED_PASSWORD` | Password for every sample account; 12 characters to 72 bytes |

A database that already has an org is refused and left as it is, with exit code 1. If the command fails part way, recreate the database before running it again.

## Members

| Username | Role | Notes |
|---|---|---|
| `admin` | Admin | Has unread notifications |
| `maja`, `jonas`, `priya` | Member | Have tickets in the active sprint |
| `sam` | Member | No assigned tickets |
| `erik` | Member | Deactivated; cannot sign in |

## Workspaces

| Key | Board | Contents |
|---|---|---|
| `WEB` | Scrum | Three completed sprints, one active on day 8 of 14, one planned, and a backlog |
| `OPS` | Kanban | Tickets done before and within the last 14 days, and a backlog |
| `DSN` | Blank | Three columns, none of them Done |
| `APP` | Scrum | No tickets |

## Scenarios

| Area | Included |
|---|---|
| Sprints | Unfinished ticket returned to the backlog, ticket dropped mid-sprint, unplanned work, reduced capacity |
| Retros | Two closed, one open, a stacked card, action items with and without an owner |
| Tickets | Every priority and close reason, reopened, blocked, waiting, unassigned, four assignees, 0 and 0.5 points, title only, long title, HTML in the title, Markdown, partly checked criteria |
| Epics | Open, closed, without tickets, without a lead, with tickets from another workspace |
| Tags | Several on one ticket, one that is not used |
| Inbox | Read and unread; assigned, mentioned and comment |
