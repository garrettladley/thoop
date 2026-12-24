-- date ranges fetched from the API in full, so the cache knows when it is complete
CREATE TABLE IF NOT EXISTS fetched_ranges (
    entity TEXT NOT NULL,
    range_start DATETIME NOT NULL,
    range_end DATETIME NOT NULL,
    fetched_at DATETIME NOT NULL,
    PRIMARY KEY (entity, range_start, range_end)
);
