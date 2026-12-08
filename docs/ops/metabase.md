---
type: Runbook
title: Connecting Metabase to the 1MC database
updated: 2026-12-08
---

# Connecting Metabase to the 1MC database

Metabase reads the 1MC database only through the views in `reporting` and `reporting_named` (DB-25, migration `00006`). This runbook gives the two Metabase logins their passwords and connects Metabase.

## 1. Give the logins passwords

Migration `00001` creates the logins without a password, so they can't sign in until this step. Run as `onemc_owner` (database app or `psql`, through the tunnel). Generate two long, different passwords and keep them in the password manager.

```sql
alter role onemc_metabase       login password '<password 1>' connection limit 5;
alter role onemc_metabase_named login password '<password 2>' connection limit 5;
```

Both are read-only (`default_transaction_read_only`), stop queries after 30 seconds, and can't read schema `public`.

## 2. Make the database reachable from Metabase

Metabase runs in its own Dokploy compose service. It can reach the 1MC database only if it shares a Docker network with it. Dokploy databases are on `dokploy-network`, so the Metabase service must be attached to that network too (Dokploy: the Metabase service → Advanced → Networks, or add `dokploy-network` as an external network in its compose file).

## 3. Add the databases in Metabase

Admin settings → Databases → Add database → PostgreSQL. Add it **twice**:

| Field | "1MC" (everyone) | "1MC named" (Desmond only) |
|---|---|---|
| Host | `one-million-personal-app-onemcdb-4vfg8l` | same |
| Port | `5432` | same |
| Database name | `onemc` | same |
| Username | `onemc_metabase` | `onemc_metabase_named` |
| Password | password 1 | password 2 |
| Schemas | Only these: `reporting` | Only these: `reporting_named` |
| SSL | off (traffic stays inside Docker's network) | same |

## 4. Permissions in Metabase

Admin settings → People → Groups: create **Named data** with Desmond only. Admin settings → Permissions:

- "1MC": All Users can view; only Administrators can write SQL.
- "1MC named": only the **Named data** group can view. All Users: no access.

The database enforces the split anyway: `onemc_metabase` can't read `reporting_named`.

## 5. Lock-down settings (done 2026-12-08)

- Served at `https://mb.jessemurah.com`. Cloudflare DNS record is DNS only (grey cloud); Dokploy issues the Let's Encrypt certificate and renews it. To proxy through Cloudflare later, set SSL/TLS to **Full (strict)** first.
- Permissions: All Users have query builder only; only Administrators write SQL. "1MC named" is visible to the **Named data** group (Desmond) only.
- Public sharing: off. Embedding: off.
- People are invited by link (no SMTP yet). Send each link privately.

