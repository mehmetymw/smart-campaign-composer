-- One row per channel, shared by all workers. It decides when the next request may leave.
CREATE TABLE send_slots (
    channel      text PRIMARY KEY CHECK (channel IN ('sms', 'email')),
    next_at      timestamptz NOT NULL DEFAULT '-infinity',
    -- Set when the provider answers 429.
    paused_until timestamptz NOT NULL DEFAULT '-infinity'
);
INSERT INTO send_slots (channel) VALUES ('sms'), ('email');

-- Each channel is taken from the queue on its own, so that one cannot hold up the other.
DROP INDEX messages_queue;
CREATE INDEX messages_queue ON messages (channel, available_at) WHERE status IN ('pending', 'sending');

-- A request answered with 429 does not count as an attempt, but the 23 hours start with it.
ALTER TABLE messages
    DROP CONSTRAINT messages_check2,
    ADD CONSTRAINT messages_first_attempt CHECK (attempts = 0 OR first_attempt_at IS NOT NULL);
