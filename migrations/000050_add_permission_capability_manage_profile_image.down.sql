-- SPDX-License-Identifier: AGPL-3.0-or-later

-- Deliberately does nothing. PostgreSQL cannot remove a value from an enum
-- type, so 'manage_profile_image' stays in permission_capability after a
-- rollback; unused (nothing else references it in a CHECK constraint), it is
-- harmless, same precedent as migration 000042_add_alert_audience_group_type.
-- Any permission_overrides row already granted with this capability also
-- stays - a harmless, orphaned grant a future re-migration-up would make
-- meaningful again.
SELECT 1;
