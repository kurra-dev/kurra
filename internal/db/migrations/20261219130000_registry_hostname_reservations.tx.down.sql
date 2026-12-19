SET statement_timeout = 0;

-- Which hosts purged tenants held is lost, and they can be taken again.
DROP TRIGGER registry_hostnames_reserve_platform ON registry_hostnames;
DROP FUNCTION registry_hostnames_reserve_platform();
DROP FUNCTION reserve_registry_hostname(text, uuid);
DROP TABLE registry_hostname_reservations;
