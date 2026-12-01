CREATE TABLE IF NOT EXISTS forge_mr_thread_seen (
    merge_request_id INTEGER NOT NULL REFERENCES forge_merge_requests(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL,
    seen_updated_at TEXT NOT NULL,
    seen_status TEXT NOT NULL DEFAULT '',
    seen_comment_count INTEGER NOT NULL DEFAULT 0,
    seen_at TEXT NOT NULL,
    PRIMARY KEY (merge_request_id, thread_id)
);

CREATE INDEX IF NOT EXISTS idx_forge_mr_events_mr_thread
    ON forge_mr_events (merge_request_id, thread_id)
    WHERE thread_id IS NOT NULL;
