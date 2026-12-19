-- Commit deletion intent alongside the metadata, including a crash before unlink.
CREATE TABLE IF NOT EXISTS tool_image_cleanup (
  storage_key TEXT PRIMARY KEY
);
CREATE TRIGGER IF NOT EXISTS queue_tool_image_cleanup
AFTER DELETE ON tool_image_artifacts
BEGIN
  INSERT OR IGNORE INTO tool_image_cleanup(storage_key) VALUES (OLD.storage_key);
END;
