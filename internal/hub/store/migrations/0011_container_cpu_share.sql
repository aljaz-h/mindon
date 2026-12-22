-- Container CPU was stored the way Docker counts it (100 = one core) but
-- shown as a share of the whole server. The hub now divides by the server's
-- cores as samples arrive; this puts the history on the same scale.
UPDATE metrics_container_raw SET
  cpu = cpu / (SELECT s.cores FROM containers c JOIN systems s ON s.id = c.system_id WHERE c.id = container_id)
  WHERE container_id IN (SELECT c.id FROM containers c JOIN systems s ON s.id = c.system_id WHERE s.cores > 1);
UPDATE metrics_container_1m SET
  cpu = cpu / (SELECT s.cores FROM containers c JOIN systems s ON s.id = c.system_id WHERE c.id = container_id),
  cpu_max = cpu_max / (SELECT s.cores FROM containers c JOIN systems s ON s.id = c.system_id WHERE c.id = container_id)
  WHERE container_id IN (SELECT c.id FROM containers c JOIN systems s ON s.id = c.system_id WHERE s.cores > 1);
UPDATE metrics_container_1h SET
  cpu = cpu / (SELECT s.cores FROM containers c JOIN systems s ON s.id = c.system_id WHERE c.id = container_id),
  cpu_max = cpu_max / (SELECT s.cores FROM containers c JOIN systems s ON s.id = c.system_id WHERE c.id = container_id)
  WHERE container_id IN (SELECT c.id FROM containers c JOIN systems s ON s.id = c.system_id WHERE s.cores > 1);
