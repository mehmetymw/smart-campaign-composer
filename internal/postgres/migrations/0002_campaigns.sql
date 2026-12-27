CREATE TABLE campaigns (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at     timestamptz NOT NULL DEFAULT now(),
    request        text NOT NULL,
    llm            text NOT NULL,
    status         text NOT NULL DEFAULT 'preparing'
                   CHECK (status IN ('preparing', 'stopped', 'failed', 'draft', 'approved')),
    -- Why the campaign stopped or failed.
    reason         text CHECK ((reason IS NOT NULL) = (status IN ('stopped', 'failed'))),
    version        integer NOT NULL DEFAULT 1,
    rule           jsonb,
    channels       text[],
    -- The user counts shown in the preview.
    audience_total integer,
    audience_sms   integer,
    audience_email integer,
    salutation     text
);

CREATE INDEX campaigns_created_at ON campaigns (created_at DESC);

CREATE TABLE campaign_contents (
    campaign_id uuid NOT NULL REFERENCES campaigns (id),
    channel     text NOT NULL CHECK (channel IN ('sms', 'email')),
    subject     text NOT NULL,
    body        text NOT NULL,
    PRIMARY KEY (campaign_id, channel)
);
