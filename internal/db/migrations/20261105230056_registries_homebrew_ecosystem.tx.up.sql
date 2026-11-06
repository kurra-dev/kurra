SET statement_timeout = 0;

ALTER TABLE registries DROP CONSTRAINT registries_ecosystem_check;
ALTER TABLE registries ADD CONSTRAINT registries_ecosystem_check CHECK (ecosystem IN (
    'npm', 'pypi', 'maven', 'nuget', 'go', 'cargo', 'rubygems', 'composer',
    'terraform', 'apt', 'rpm', 'apk', 'docker', 'helm', 'homebrew'
));

-- Homebrew registries can only mirror ghcr.io: the bottle map and stored
-- indexes are shared by every homebrew registry and assume that upstream.
ALTER TABLE registries ADD CONSTRAINT registries_homebrew_mirror_ghcr CHECK (
    ecosystem <> 'homebrew' OR (kind = 'mirror' AND upstream_url = 'https://ghcr.io')
);
