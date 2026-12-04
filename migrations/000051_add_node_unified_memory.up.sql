-- SPDX-License-Identifier: AGPL-3.0-or-later

-- Lets a node declare that its GPU and system memory are the same physical
-- pool (a Spark or similar unified-memory device) and reserve some of that
-- pool so a container launch cannot use all of it, leaving room for other
-- GPU-using applications on the node (managing those applications is a
-- separate concern, out of scope here). See SCHEMA.md Nodes and
-- PLANNING.md's Decisions Log entry for this change.
ALTER TABLE nodes
    ADD COLUMN is_unified_memory boolean NOT NULL DEFAULT false,
    ADD COLUMN memory_reserved_gb numeric NOT NULL DEFAULT 0;
