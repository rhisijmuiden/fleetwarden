-- Windows Update server cache: the download files of Windows updates as
-- agents report them, and which of them the server holds.
CREATE TABLE wu_files (
	url text PRIMARY KEY,
	name text NOT NULL,
	sha1 text NOT NULL DEFAULT '',     -- from the Microsoft file name, when it has one
	sha256 text NOT NULL DEFAULT '',   -- set once downloaded
	size bigint NOT NULL DEFAULT 0,
	state text NOT NULL DEFAULT 'new', -- new, queued, downloading, ready, failed
	error text NOT NULL DEFAULT '',
	attempts int NOT NULL DEFAULT 0,
	first_seen_at timestamptz NOT NULL DEFAULT now(),
	needed_at timestamptz,             -- last time an approved update needed it
	ready_at timestamptz,
	bytes_served bigint NOT NULL DEFAULT 0
);
CREATE INDEX wu_files_sha256 ON wu_files (sha256) WHERE sha256 <> '';
CREATE INDEX wu_files_state ON wu_files (state);

CREATE TABLE wu_update_files (
	update_id text NOT NULL,
	leaf_id text NOT NULL DEFAULT '',
	url text NOT NULL REFERENCES wu_files (url) ON DELETE CASCADE,
	seen_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (update_id, url)
);
CREATE INDEX wu_update_files_url ON wu_update_files (url);
