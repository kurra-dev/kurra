SET statement_timeout = 0;

-- A hosted Terraform module or provider is filed in the catalog as a mirror's
-- is: ecosystem terraform-published, named modules/{namespace}/{name}/{system}
-- or providers/{namespace}/{type}. It was filed under terraform-modules-published
-- and terraform-providers-published with the bare address. storage_key is
-- unchanged: objects are not renamed.
UPDATE cached_artifacts
   SET ecosystem = 'terraform-published', name = 'modules/' || name
 WHERE ecosystem = 'terraform-modules-published';

UPDATE cached_artifacts
   SET ecosystem = 'terraform-published', name = 'providers/' || name
 WHERE ecosystem = 'terraform-providers-published';

-- A removed or purged version's files were left in the catalog. Drop them: the
-- catalog lists a hosted version while it is live.
DELETE FROM cached_artifacts c
 USING terraform_module_package_versions v
  JOIN terraform_module_packages p ON p.id = v.package_id
 WHERE v.state IN ('removed', 'purged')
   AND c.tenant_id = v.tenant_id
   AND c.ecosystem = 'terraform-published'
   AND c.name = 'modules/' || p.namespace || '/' || p.name || '/' || p.system
   AND c.version = v.version
   AND starts_with(c.storage_key, v.registry_id::text || '/');

DELETE FROM cached_artifacts c
 USING terraform_provider_versions v
  JOIN terraform_providers p ON p.id = v.provider_id
 WHERE v.state IN ('removed', 'purged')
   AND c.tenant_id = v.tenant_id
   AND c.ecosystem = 'terraform-published'
   AND c.name = 'providers/' || p.namespace || '/' || p.type
   AND c.version = v.version
   AND starts_with(c.storage_key, v.registry_id::text || '/');
