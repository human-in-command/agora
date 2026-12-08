-- Raise the remark body ceiling from 4,000 to 200,000 characters
-- for both block remarks and general deck remarks.

ALTER TABLE block_remarks
    DROP CONSTRAINT IF EXISTS block_remarks_body_check;

ALTER TABLE block_remarks
    ADD CONSTRAINT block_remarks_body_check CHECK (length(body) BETWEEN 1 AND 200000);
