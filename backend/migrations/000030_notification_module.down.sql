DROP INDEX IF EXISTS ix_notification_broadcast_batches_claim;
DROP INDEX IF EXISTS ix_notification_broadcasts_org_status;
DROP INDEX IF EXISTS ux_notification_broadcast_idempotency;
DROP TABLE IF EXISTS notification_broadcast_batches;
DROP TABLE IF EXISTS notification_broadcasts;
DROP TABLE IF EXISTS notification_event_receipts;
DROP INDEX IF EXISTS ix_notification_recipients_unread;
DROP INDEX IF EXISTS ix_notification_recipients_user_created;
DROP TABLE IF EXISTS notification_recipients;
DROP INDEX IF EXISTS ux_notification_source_event_category;
DROP INDEX IF EXISTS ix_notifications_org_branch_created;
DROP INDEX IF EXISTS ix_notifications_org_created;
DROP TABLE IF EXISTS notifications;
DROP INDEX IF EXISTS ix_category_policies_owner;
DROP TABLE IF EXISTS category_policies;
DROP INDEX IF EXISTS ux_notification_preference;
DROP TABLE IF EXISTS notification_preferences;
DROP INDEX IF EXISTS ux_branches_organization_id_id;
DROP INDEX IF EXISTS ux_users_organization_id_id;
DO $$
BEGIN
  IF to_regclass('notification_reads_legacy_000012') IS NOT NULL
     AND to_regclass('notification_reads') IS NULL THEN
    ALTER TABLE notification_reads_legacy_000012 RENAME TO notification_reads;
  END IF;
  IF to_regclass('notifications_legacy_000012') IS NOT NULL
     AND to_regclass('notifications') IS NULL THEN
    ALTER TABLE notifications_legacy_000012 RENAME TO notifications;
  END IF;
END;
$$;
