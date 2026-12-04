ALTER TABLE events
  ADD COLUMN classification TEXT NOT NULL DEFAULT 'internal'
  CHECK (classification IN ('public', 'internal', 'sensitive', 'secret'));

CREATE INDEX idx_events_classification_created_at
  ON events(classification, created_at);
