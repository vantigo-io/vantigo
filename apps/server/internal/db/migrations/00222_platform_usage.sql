-- +goose Up
-- The usage counters (Kubernetes readiness design KR31–KR43,
-- docs/superpowers/specs/2026-11-21-kubernetes-readiness-design.md): what
-- GET /management/usage answers a billing collector. Process-wide
-- infrastructure owned by no module, written by internal/usage only.

-- One row per metric and UTC day. metric is a name of internal/usage, a
-- contract with whoever bills by it: names are only ever added. A count is
-- added to, seats.max is raised (GREATEST), and neither is ever lowered or
-- derived from the business tables, whose rows retention and erasure delete.
CREATE TABLE platform.usage_counters (
    metric text   NOT NULL,
    day    date   NOT NULL,
    value  bigint NOT NULL,
    PRIMARY KEY (metric, day),
    CONSTRAINT ck_usage_counters_metric CHECK (metric <> ''),
    CONSTRAINT ck_usage_counters_value CHECK (value >= 0)
);
-- The endpoint reads, and the retention pass deletes, by day.
CREATE INDEX ix_usage_counters_day ON platform.usage_counters (day);

-- One row per person and UTC day they used Vantigo (KR43). user_id is the
-- opaque id and nothing else, with no foreign key on purpose: the row is a
-- billing record, kept 400 days after the person is deleted or erased, so a
-- past bill stays reproducible (the design's owner decision 8).
CREATE TABLE platform.usage_active_users (
    day     date NOT NULL,
    user_id uuid NOT NULL,
    PRIMARY KEY (day, user_id)
);

-- +goose Down
DROP TABLE platform.usage_active_users;
DROP TABLE platform.usage_counters;
