-- Record when a human decision on a permission request was handed to the
-- connector, so a decision is marked delivered the first time only.
ALTER TABLE permission_requests
    ADD COLUMN IF NOT EXISTS delivered_at TIMESTAMPTZ;
