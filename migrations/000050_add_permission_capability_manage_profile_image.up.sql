-- SPDX-License-Identifier: AGPL-3.0-or-later

-- A second permission_overrides capability: manage_profile_image, letting a
-- granted PowerDev set a Model profile's free-typed container image
-- override (PLANNING.md Decisions Log, 2026-10-30 and the
-- image-permission-gating entry). See SCHEMA.md Permission overrides.
--
-- This is its own migration on purpose: PostgreSQL cannot use a new enum
-- value in the same transaction that adds it, same reasoning as migration
-- 000042_add_alert_audience_group_type.
ALTER TYPE permission_capability ADD VALUE IF NOT EXISTS 'manage_profile_image';
