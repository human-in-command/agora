ALTER TABLE breadcrumbs DROP CONSTRAINT IF EXISTS breadcrumbs_line_check;
ALTER TABLE breadcrumbs
    ADD CONSTRAINT breadcrumbs_line_check CHECK (length(line) <= 2000);
