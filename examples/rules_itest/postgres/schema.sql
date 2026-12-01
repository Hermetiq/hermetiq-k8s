CREATE TABLE visits (
    id         bigserial   PRIMARY KEY,
    page       text        NOT NULL,
    visited_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX visits_page_idx ON visits (page);
