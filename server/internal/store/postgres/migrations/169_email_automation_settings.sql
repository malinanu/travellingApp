-- Email automation switches and timings (email plan E9).
--
-- One row per catalogue email an admin has changed on the Email
-- automations page; an email with no row uses the defaults in code
-- (email_automation.go). The row keyed 'quiet_hours' holds the quiet-hours
-- window for non-urgent email. timings maps a timing name (for example
-- hours_before) to a whole number; values the code doesn't know, or that
-- fall outside its allowed range, are ignored at send time.
CREATE TABLE IF NOT EXISTS email_automation_settings (
    email_key  TEXT PRIMARY KEY,
    enabled    BOOLEAN NOT NULL DEFAULT TRUE,
    timings    JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_by TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
