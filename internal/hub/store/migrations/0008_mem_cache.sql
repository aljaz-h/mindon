-- Page cache and buffers (reclaimable memory), for the stacked memory chart.
ALTER TABLE metrics_host_raw ADD COLUMN mem_cache INTEGER NOT NULL DEFAULT 0;
ALTER TABLE metrics_host_1m ADD COLUMN mem_cache INTEGER;
ALTER TABLE metrics_host_1h ADD COLUMN mem_cache INTEGER;
