-- Creates the Notification module's durable in-app inbox tables.
-- See docs/adr/NOTIFICATION_CONTRACT.md §6 (database contract).
-- No cascading deletes from user, branch, or source aggregate into
-- historical notification content.

-- Preserve the original inbox tables as a rollback/archive source. In
-- particular, do not discard user notifications during an upgrade.
DO $$
BEGIN
  IF to_regclass('notifications') IS NOT NULL
     AND to_regclass('notifications_legacy_000012') IS NULL THEN
    ALTER TABLE notifications RENAME TO notifications_legacy_000012;
  END IF;
  IF to_regclass('notification_reads') IS NOT NULL
     AND to_regclass('notification_reads_legacy_000012') IS NULL THEN
    ALTER TABLE notification_reads RENAME TO notification_reads_legacy_000012;
  END IF;
END;
$$;

CREATE UNIQUE INDEX ux_users_organization_id_id
  ON users (organization_id, id);

CREATE UNIQUE INDEX ux_branches_organization_id_id
  ON branches (organization_id, id);

CREATE TABLE notifications (
  id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id       UUID NOT NULL REFERENCES organizations(id),
  branch_id             UUID REFERENCES branches(id),
  event_id              UUID,
  source_module         VARCHAR(64) NOT NULL
    CHECK (source_module ~ '^[a-z][a-z0-9_]*$'),
  source_event_type     VARCHAR(128) NOT NULL
    CHECK (source_event_type ~ '^[a-z][a-z0-9_.-]*$'),
  source_aggregate_type VARCHAR(64) NOT NULL
    CHECK (source_aggregate_type ~ '^[a-z][a-z0-9_]*$'),
  source_aggregate_id   UUID,
  source_aggregate_version BIGINT,
  type                  VARCHAR(128) NOT NULL,
  priority              VARCHAR(16) NOT NULL
    CHECK (priority IN ('low', 'normal', 'high', 'critical')),
  title                 TEXT NOT NULL CHECK (char_length(title) <= 200),
  message               TEXT NOT NULL CHECK (char_length(message) <= 2000),
  data                  JSONB NOT NULL DEFAULT '{}'::jsonb
    CHECK (jsonb_typeof(data) = 'object'),
  action_url            TEXT,
  created_by_user_id    UUID REFERENCES users(id),
  content_version       INTEGER NOT NULL DEFAULT 1 CHECK (content_version > 0),
  created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
  expires_at            TIMESTAMPTZ,
  CONSTRAINT ck_notification_expires_after_created
    CHECK (expires_at IS NULL OR expires_at > created_at),
  CONSTRAINT ck_notification_action_url_internal
    CHECK (
      action_url IS NULL OR (
        action_url ~ '^/[a-zA-Z0-9][a-zA-Z0-9_/-]*$'
        AND action_url !~ '(^|/)\.\.?(/|$)'
      )
    ),
  CONSTRAINT ux_notification_org_id UNIQUE (organization_id, id),
  CONSTRAINT fk_notification_branch_tenant
    FOREIGN KEY (organization_id, branch_id) REFERENCES branches(organization_id, id),
  CONSTRAINT fk_notification_creator_tenant
    FOREIGN KEY (organization_id, created_by_user_id) REFERENCES users(organization_id, id)
);

CREATE INDEX ix_notifications_org_created
  ON notifications (organization_id, created_at DESC, id DESC);

CREATE INDEX ix_notifications_org_branch_created
  ON notifications (organization_id, branch_id, created_at DESC, id DESC);

CREATE UNIQUE INDEX ux_notification_source_event_category
  ON notifications (organization_id, event_id, type)
  WHERE event_id IS NOT NULL;

CREATE TABLE notification_recipients (
  id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id  UUID NOT NULL REFERENCES organizations(id),
  notification_id  UUID NOT NULL REFERENCES notifications(id) ON DELETE CASCADE,
  user_id          UUID NOT NULL REFERENCES users(id),
  read_at          TIMESTAMPTZ,
  dismissed_at     TIMESTAMPTZ,
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT ux_notification_recipient_unique
    UNIQUE (organization_id, notification_id, user_id),
  FOREIGN KEY (organization_id, notification_id)
    REFERENCES notifications(organization_id, id) ON DELETE CASCADE,
  FOREIGN KEY (organization_id, user_id)
    REFERENCES users(organization_id, id)
);

CREATE INDEX ix_notification_recipients_user_created
  ON notification_recipients (organization_id, user_id, created_at DESC, notification_id DESC);

CREATE INDEX ix_notification_recipients_unread
  ON notification_recipients (organization_id, user_id, created_at DESC, notification_id DESC)
  WHERE read_at IS NULL AND dismissed_at IS NULL;

CREATE TABLE notification_event_receipts (
  organization_id UUID NOT NULL REFERENCES organizations(id),
  consumer_name   VARCHAR(128) NOT NULL,
  event_id        UUID NOT NULL,
  event_type      VARCHAR(128) NOT NULL,
  processed_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  result          VARCHAR(16) NOT NULL
    CHECK (result IN ('created', 'suppressed', 'ignored')),
  notification_id UUID REFERENCES notifications(id),
  payload_hash    TEXT,
  PRIMARY KEY (organization_id, consumer_name, event_id),
  FOREIGN KEY (organization_id, notification_id)
    REFERENCES notifications(organization_id, id)
);

CREATE TABLE notification_broadcasts (
  id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id  UUID NOT NULL REFERENCES organizations(id),
  creator_user_id  UUID NOT NULL REFERENCES users(id),
  scope            VARCHAR(16) NOT NULL
    CHECK (scope IN ('org', 'branch', 'role', 'user')),
  target_id        UUID,
  title            TEXT NOT NULL CHECK (char_length(title) <= 200),
  message          TEXT NOT NULL CHECK (char_length(message) <= 2000),
  priority         VARCHAR(16) NOT NULL DEFAULT 'normal'
    CHECK (priority IN ('low', 'normal', 'high', 'critical')),
  action_url       TEXT,
  status           VARCHAR(16) NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending', 'processing', 'completed', 'partial', 'failed', 'cancelled')),
  requested_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  started_at       TIMESTAMPTZ,
  finished_at      TIMESTAMPTZ,
  audience_count   INTEGER NOT NULL DEFAULT 0 CHECK (audience_count >= 0),
  inserted_count   INTEGER NOT NULL DEFAULT 0 CHECK (inserted_count >= 0),
  suppressed_count INTEGER NOT NULL DEFAULT 0 CHECK (suppressed_count >= 0),
  failed_count     INTEGER NOT NULL DEFAULT 0 CHECK (failed_count >= 0),
  idempotency_key  VARCHAR(255) NOT NULL,
  request_hash     VARCHAR(64) NOT NULL,
  failure_code     VARCHAR(48),
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT ux_notification_broadcast_idempotency UNIQUE (organization_id, idempotency_key),
  CONSTRAINT ux_notification_broadcast_org_id UNIQUE (organization_id, id),
  FOREIGN KEY (organization_id, creator_user_id)
    REFERENCES users(organization_id, id)
);

CREATE INDEX ix_notification_broadcasts_org_status
  ON notification_broadcasts (organization_id, status, requested_at DESC);

CREATE TABLE notification_broadcast_batches (
  id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id  UUID NOT NULL REFERENCES organizations(id),
  broadcast_id     UUID NOT NULL REFERENCES notification_broadcasts(id) ON DELETE CASCADE,
  batch_number     INTEGER NOT NULL CHECK (batch_number > 0),
  status           VARCHAR(16) NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending', 'processing', 'completed', 'retry', 'failed', 'cancelled')),
  lease_owner      VARCHAR(128),
  lease_until      TIMESTAMPTZ,
  lease_generation INTEGER NOT NULL DEFAULT 0,
  attempt_count    INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
  next_attempt_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_error_code  VARCHAR(48),
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT ux_notification_broadcast_batch UNIQUE (organization_id, broadcast_id, batch_number),
  FOREIGN KEY (organization_id, broadcast_id)
    REFERENCES notification_broadcasts(organization_id, id) ON DELETE CASCADE
);

CREATE INDEX ix_notification_broadcast_batches_claim
  ON notification_broadcast_batches (status, next_attempt_at, lease_until, id)
  WHERE status IN ('pending', 'retry');

CREATE TABLE notification_preferences (
  id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id  UUID NOT NULL REFERENCES organizations(id),
  user_id          UUID NOT NULL REFERENCES users(id),
  category         VARCHAR(128) NOT NULL,
  channel          VARCHAR(32) NOT NULL DEFAULT 'in_app',
  enabled          BOOLEAN NOT NULL DEFAULT true,
  version          INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT ux_notification_preference UNIQUE (organization_id, user_id, category, channel),
  FOREIGN KEY (organization_id, user_id)
    REFERENCES users(organization_id, id)
);

CREATE TABLE category_policies (
  category         VARCHAR(128) PRIMARY KEY,
  owner_module     VARCHAR(64) NOT NULL
    CHECK (owner_module ~ '^[a-z][a-z0-9_]*$'),
  default_priority VARCHAR(16) NOT NULL DEFAULT 'normal'
    CHECK (default_priority IN ('low', 'normal', 'high', 'critical')),
  mandatory        BOOLEAN NOT NULL DEFAULT false,
  preference_policy VARCHAR(32) NOT NULL DEFAULT 'configurable'
    CHECK (preference_policy IN ('configurable', 'mandatory_only')),
  content_version  INTEGER NOT NULL DEFAULT 1 CHECK (content_version > 0),
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ix_category_policies_owner ON category_policies (owner_module);

-- Seed controlled categories (contract §5.1 examples).
INSERT INTO category_policies (category, owner_module, default_priority, mandatory, preference_policy, content_version) VALUES
  ('inventory.low_stock', 'inventory', 'high', false, 'configurable', 1),
  ('inventory.expiry_soon', 'inventory', 'high', false, 'configurable', 1),
  ('inventory.adjustment_posted', 'inventory', 'normal', false, 'configurable', 1),
  ('inventory.transfer_pending', 'inventory', 'normal', false, 'configurable', 1),
  ('purchase.approval_needed', 'purchase', 'high', false, 'configurable', 1),
  ('purchase.receipt_posted', 'purchase', 'normal', false, 'configurable', 1),
  ('purchase.payment_due', 'purchase', 'high', false, 'configurable', 1),
  ('sale.refund_completed', 'sale', 'normal', false, 'configurable', 1),
  ('sale.voided', 'sale', 'high', false, 'configurable', 1),
  ('ledger.period_closed', 'ledger', 'normal', false, 'configurable', 1),
  ('report.ready', 'report', 'normal', false, 'configurable', 1),
  ('report.failed', 'report', 'high', false, 'configurable', 1),
  ('ai.forecast_ready', 'ai', 'normal', false, 'configurable', 1),
  ('ai.forecast_failed', 'ai', 'high', false, 'configurable', 1),
  ('system.security_notice', 'system', 'critical', true, 'mandatory_only', 1),
  ('system.broadcast', 'system', 'normal', false, 'configurable', 1);

-- Migrate legacy per-user inbox entries. Records remain in the legacy tables
-- so old broadcast rows without explicit recipients remain recoverable.
INSERT INTO notifications (
  id, organization_id, branch_id, source_module, source_event_type,
  source_aggregate_type, source_aggregate_id, type, priority, title, message,
  data, action_url, created_by_user_id, created_at, expires_at
)
SELECT
  n.id, n.organization_id,
  CASE WHEN n.branch_id IS NULL OR EXISTS (
    SELECT 1 FROM branches b WHERE b.id = n.branch_id AND b.organization_id = n.organization_id
  ) THEN n.branch_id ELSE NULL END,
  'legacy', 'legacy.imported',
  'legacy_notification', n.id, n.type,
  CASE WHEN n.priority IN ('low', 'normal', 'high', 'critical') THEN n.priority ELSE 'normal' END,
  left(n.title, 200), left(n.message, 2000),
  CASE WHEN jsonb_typeof(n.data) = 'object' THEN n.data ELSE '{}'::jsonb END,
  CASE
    WHEN n.action_url ~ '^/[a-zA-Z0-9][a-zA-Z0-9_/-]*$'
      AND n.action_url !~ '(^|/)\.\.?(/|$)'
    THEN n.action_url
    ELSE NULL
  END,
  CASE WHEN n.created_by_user_id IS NULL OR EXISTS (
    SELECT 1 FROM users u WHERE u.id = n.created_by_user_id AND u.organization_id = n.organization_id
  ) THEN n.created_by_user_id ELSE NULL END,
  n.created_at,
  CASE WHEN n.expires_at > n.created_at THEN n.expires_at ELSE NULL END
FROM notifications_legacy_000012 AS n
JOIN users AS u ON u.id = n.user_id AND u.organization_id = n.organization_id
WHERE n.user_id IS NOT NULL
  AND n.deleted_at IS NULL
ON CONFLICT (id) DO NOTHING;

INSERT INTO notification_recipients (
  organization_id, notification_id, user_id, read_at, created_at
)
SELECT
  n.organization_id, n.id, n.user_id, r.read_at, n.created_at
FROM notifications_legacy_000012 AS n
JOIN users AS u ON u.id = n.user_id AND u.organization_id = n.organization_id
LEFT JOIN notification_reads_legacy_000012 AS r
  ON r.notification_id = n.id AND r.user_id = n.user_id
WHERE n.user_id IS NOT NULL
  AND n.deleted_at IS NULL
ON CONFLICT (organization_id, notification_id, user_id) DO NOTHING;
