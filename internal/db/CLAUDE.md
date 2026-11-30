# Repository layer (internal/db)

Loaded when working in `internal/db/`. The repository layer is the only place that
accesses the database; the rules for it are in `.claude/rules/database.md`. The full
data model, which every query here must match, follows.

@../../SCHEMA.md
