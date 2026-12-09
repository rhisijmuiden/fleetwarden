-- Software part 2: Microsoft 365 Apps packages. They install from
-- Microsoft's Office CDN with the Office Deployment Tool; the package keeps
-- the configuration (products, channel, languages, apps, updates) as JSON.

ALTER TABLE software_packages DROP CONSTRAINT software_packages_source_check;
ALTER TABLE software_packages ADD CONSTRAINT software_packages_source_check
    CHECK (source IN ('winget', 'upload', 'apt', 'url', 'script', 'm365'));

ALTER TABLE software_packages ADD COLUMN office jsonb;
