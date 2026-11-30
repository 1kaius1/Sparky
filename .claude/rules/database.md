---
paths:
  - "migrations/**"
  - "internal/db/**"
  - "SCHEMA.md"
---

# Database and schema rules

Loaded when working in `migrations/`, `internal/db/` or `SCHEMA.md`.

Before writing or changing a migration, read `SCHEMA.md` in full (it is the data
model, and it must change in the same commit as the migration). Working in
`internal/db/` loads it automatically.

## Database Migrations

```bash
migrate -path migrations/ -database "${DATABASE_URL}" up
migrate -path migrations/ -database "${DATABASE_URL}" version
migrate -path migrations/ -database "${DATABASE_URL}" down 1
```

**Never run a destructive migration against production without explicit
instruction.** Schema changes must be reflected in `SCHEMA.md` in the same change -
that file should always describe what the migrations actually produce.

- All schema changes must be expressed as migration files, reflected in `SCHEMA.md`
  in the same change
- Migration files are never edited after being applied to any environment - create a
  new migration instead
- Never write raw SQL strings outside the repository layer; all queries must use
  parameterized statements - no string interpolation or concatenation to build
  queries
- The repository layer is the only place that accesses the database directly
