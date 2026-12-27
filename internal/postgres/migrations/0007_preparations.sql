ALTER TABLE campaigns
    -- Grows each time the campaign is prepared. Only the latest preparation may save its result.
    ADD preparation   integer NOT NULL DEFAULT 1,
    -- A campaign that is still preparing after this time has lost its process.
    ADD prepare_until timestamptz NOT NULL DEFAULT now();
