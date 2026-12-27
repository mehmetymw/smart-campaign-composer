ALTER TABLE messages
    -- Grows each time a worker takes the message. Only the latest worker may still change it.
    ADD claim            integer NOT NULL DEFAULT 0,
    ADD attempts         integer NOT NULL DEFAULT 0,
    ADD first_attempt_at timestamptz CHECK ((first_attempt_at IS NOT NULL) = (attempts > 0)),
    -- A request may be on its way right now.
    ADD requesting       boolean NOT NULL DEFAULT false CHECK (NOT requesting OR status = 'sending'),
    -- An earlier attempt may have been accepted by the provider. Never goes back to false.
    ADD maybe_accepted   boolean NOT NULL DEFAULT false;

COMMENT ON COLUMN messages.available_at IS
    'When a worker may take the message: a pending one after its wait, a sending one after its worker has lost it';

DROP INDEX messages_queue;
CREATE INDEX messages_queue ON messages (available_at) WHERE status IN ('pending', 'sending');

-- Left behind by workers that crashed before claims could expire.
UPDATE messages SET attempts = 1, first_attempt_at = available_at, requesting = true WHERE status = 'sending';
