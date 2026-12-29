SELECT VERSION() AS server_version, @@version_comment AS distribution,
       @@bind_address AS bind_address, @@port AS port, DATABASE() AS db, CURRENT_USER() AS account;
SELECT @@transaction_isolation AS isolation_level, @@default_storage_engine AS engine,
       @@log_bin AS log_bin, @@character_set_database AS db_charset, @@collation_database AS db_collation;
SHOW GRANTS;
CREATE TABLE g0c_bootstrap_probe (id INT PRIMARY KEY) ENGINE=InnoDB;
START TRANSACTION;
INSERT INTO g0c_bootstrap_probe VALUES (7);
SELECT COUNT(*) AS rows_before_rollback FROM g0c_bootstrap_probe;
ROLLBACK;
SELECT COUNT(*) AS rows_after_rollback FROM g0c_bootstrap_probe;
DROP TABLE g0c_bootstrap_probe;
SELECT COUNT(*) AS tables_after_drop FROM information_schema.tables
 WHERE table_schema = 'g0c' AND table_name = 'g0c_bootstrap_probe';
