-- SPDX-License-Identifier: AGPL-3.0-or-later

ALTER TABLE nodes
    DROP COLUMN is_unified_memory,
    DROP COLUMN memory_reserved_gb;
