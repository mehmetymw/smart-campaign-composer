-- The approved audience and the sending queue at the same time.
CREATE TABLE messages (
    -- Also the idempotency key sent to the provider.
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    campaign_id  uuid NOT NULL REFERENCES campaigns (id),
    user_id      bigint NOT NULL REFERENCES users (id),
    channel      text NOT NULL CHECK (channel IN ('sms', 'email')),
    -- Copied at approval, so every attempt produces the same text.
    first_name   text,
    address      text NOT NULL,
    status       text NOT NULL DEFAULT 'pending'
                 CHECK (status IN ('pending', 'sending', 'sent', 'failed', 'skipped', 'uncertain')),
    reason       text CHECK ((reason IS NOT NULL) = (status IN ('failed', 'skipped', 'uncertain'))),
    available_at timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz CHECK ((finished_at IS NULL) = (status IN ('pending', 'sending'))),
    UNIQUE (campaign_id, user_id, channel)
);

CREATE INDEX messages_queue ON messages (available_at) WHERE status = 'pending';
