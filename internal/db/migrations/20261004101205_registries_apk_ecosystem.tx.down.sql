SET statement_timeout = 0;

DELETE FROM registries WHERE ecosystem = 'apk';
ALTER TABLE registries DROP CONSTRAINT registries_ecosystem_check;
ALTER TABLE registries ADD CONSTRAINT registries_ecosystem_check CHECK (ecosystem IN (
    'npm', 'pypi', 'maven', 'nuget', 'go', 'cargo', 'rubygems', 'composer',
    'terraform', 'apt', 'rpm', 'docker', 'helm'
));
