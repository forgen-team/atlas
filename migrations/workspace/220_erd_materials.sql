-- Relation view (관계도) materials computed at the graph stage (internal/flow
-- erd_store.go): the screen and API rows, the tables they reach and their
-- links (screen → API, API → table with read/write), so GET …/flow/erd reads
-- them instead of walking every route's calls. One row per noise variant
-- ('code' = noise left out); cache_key is the flow index key the rows were
-- computed for — a request whose key differs computes the view itself.
CREATE TABLE erd_materials (
  variant TEXT PRIMARY KEY,
  cache_key TEXT NOT NULL,
  body_json TEXT NOT NULL,
  made_at TEXT NOT NULL
);
