-- Content-safety findings that let a request through: prompt-injection rules
-- in log-only mode, and moderation calls that failed open. NULL = none.
ALTER TABLE request_logs ADD COLUMN safety_note TEXT;
