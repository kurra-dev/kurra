SET statement_timeout = 0;

UPDATE cached_artifacts
   SET ecosystem = 'terraform-modules-published', name = substr(name, length('modules/') + 1)
 WHERE ecosystem = 'terraform-published' AND name LIKE 'modules/%';

UPDATE cached_artifacts
   SET ecosystem = 'terraform-providers-published', name = substr(name, length('providers/') + 1)
 WHERE ecosystem = 'terraform-published' AND name LIKE 'providers/%';
