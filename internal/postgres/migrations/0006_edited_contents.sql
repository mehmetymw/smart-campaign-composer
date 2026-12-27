-- Whether the marketer has changed what the LLM wrote.
ALTER TABLE campaign_contents ADD edited boolean NOT NULL DEFAULT false;
