SET statement_timeout = 0;

ALTER TABLE registries DROP CONSTRAINT registries_homebrew_mirror_ghcr;
DELETE FROM registries WHERE ecosystem = 'homebrew';
ALTER TABLE registries DROP CONSTRAINT registries_ecosystem_check;
ALTER TABLE registries ADD CONSTRAINT registries_ecosystem_check CHECK (ecosystem IN (
    'npm', 'pypi', 'maven', 'nuget', 'go', 'cargo', 'rubygems', 'composer',
    'terraform', 'apt', 'rpm', 'apk', 'docker', 'helm'
));
