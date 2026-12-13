---
name: vmcp-local-deploy
description: Update and verify the existing local vMCP Docker Compose installation from the current checkout. Use for “local kuruluma uygula”, “lokale deploy et”, “yerel kurulumu güncelle” or equivalent requests. Excludes releases, Kubernetes and production.
---

# Update the local vMCP lab

Run from the repository root. Use the current working tree unless the user names
a specific revision. Record `git status -sb` and `git describe --tags --always --dirty`.
Do not switch branches, pull, publish, commit or discard changes as part of a deploy.
If the requested revision differs, resolve the target before proceeding.

## Preflight

- Confirm Docker targets the local machine. Check `docker compose ls` and
  `docker compose -f deploy/manual/compose.yaml ps`. Expect project `vmcp-manual`
  from this checkout, with a running database and web console. Stop on a
  different project path, missing original .env, or inaccessible state. Do not
  bootstrap a replacement lab or generate new keys for an existing database.
- Use the repository Go toolchain, Python 3, Node/npm and Docker Compose.
  Run `npm ci --prefix web` on a fresh checkout. The launcher formats web
  sources and builds from disk. Check for user edits first and preserve them.
- Only perform the update when requested. For status checks, skip backup and
  startup and run the verification commands only.

## Back up and apply

Use this block in a single shell. Keep the printed backup path for recovery.
The inventory records counts and hashes of IDs and versions. The dump contains
sensitive data and stays under the ignored local directory.

```sh
(
  set -eu
  inventory="$PWD/.agents/skills/vmcp-local-deploy/scripts/inventory.py"
  cd deploy/manual
  test -s .env && test -d .local/bin && test -d .local/web || exit 1
  mkdir -p .local/backups
  backup=$(mktemp -d .local/backups/pre-update.XXXXXXXX)
  echo "Backup under deploy/manual/$backup"
  python3 "$inventory" > "$backup/before"
  docker compose exec -T db pg_dump -U vmcp -Fc vmcp > "$backup/db.dump"
  docker compose exec -T db pg_restore -l < "$backup/db.dump" > /dev/null
  cp -R .local/bin .local/web "$backup/"
  ./start.sh
  python3 check.py
  python3 "$inventory" > "$backup/after"
  diff -u "$backup/before" "$backup/after"
)
```

The launcher builds native Docker targets, sets the gateway version from the Helm
chart, formats and builds the frontend, runs migrations and prepares certificates.
It recreates the application services using the existing database volume.
Never run `down -v`, replace .env or delete managed certificates during an update.

## Verify and report

- `python3 deploy/manual/check.py` verifies both readiness endpoints, console
  authentication, MCP discovery and echo, OpenAPI previews and REST fixtures.
  Run `python3 .agents/skills/vmcp-local-deploy/scripts/inventory.py` for the
  current inventory. Compare with the saved baseline if the shell stopped early.
- For UI changes, use a fresh browser context at http://127.0.0.1:15173/.
  Read LAB_ADMIN_TOKEN in memory from deploy/manual/.env without printing it.
  Expand Admin sign-in if needed. Verify Connections after login. Navigate via
  in-app links to the affected view to preserve the session. For tool changes,
  open Virtual Servers → a server with tools → Capabilities → Details → Input
  schema. Do not create fixtures or execute user tools to force a check.
- Check `git status -sb` again. Report revision, console link, backup location,
  verification results and any skipped checks, source changes or inventory drift.
- On failure, inspect Compose status and relevant service logs locally. Redact
  credentials. Stop before an unrequested restore or database reset. If the
  inventory changed, investigate concurrent edits or migrations before claiming
  success. Retain the original backup across retries.
