// Response and request shapes of the SSO connection API (enterprise/sso/routes.go).

export type SsoProtocol = "oidc" | "saml";

/** One SSO connection. The client secret is never returned: `has_client_secret` says one is stored. */
export interface SsoConnection {
  id: string;
  organization_id: string;
  protocol: SsoProtocol;
  name: string;
  enabled: boolean;
  status: "active" | "disabled";
  /** The default mapping, granted only when no rule matches. Both absent: no match, no access. */
  default_tenant_id?: string;
  default_role?: string;
  oidc_issuer?: string;
  oidc_client_id?: string;
  oidc_scopes?: string[];
  has_client_secret: boolean;
  saml_idp_sso_url?: string;
  saml_idp_entity_id?: string;
  saml_idp_cert_pem?: string;
  saml_idp_cert_expires_at?: string;
  /** The entity id kurra presents to the identity provider. */
  saml_sp_entity_id?: string;
  /** The values entered at the identity provider. */
  login_url: string;
  callback_url?: string;
  acs_url?: string;
  metadata_url?: string;
  created_by?: string;
  created_at: string;
  updated_at: string;
}

/** One rule: an attribute value mapped to one (tenant, role). Several rules may share an attribute and value. */
export interface SsoMappingRule {
  id: string;
  organization_id: string;
  connection_id: string;
  attribute: string;
  match: "exact";
  value: string;
  tenant_id: string;
  role: string;
  created_by?: string;
  created_at: string;
}

export interface SsoMappingTarget {
  tenant_id: string;
  role: string;
}

export interface CreateSsoConnectionBody {
  protocol: SsoProtocol;
  name: string;
  oidc_issuer?: string;
  oidc_client_id?: string;
  oidc_client_secret?: string;
  oidc_scopes?: string[];
  saml_idp_sso_url?: string;
  saml_idp_entity_id?: string;
  saml_idp_cert_pem?: string;
  saml_idp_metadata_xml?: string;
  saml_sp_entity_id?: string;
  default_tenant_id?: string;
  default_role?: string;
}

export type UpdateSsoConnectionBody = Partial<
  Omit<CreateSsoConnectionBody, "protocol" | "oidc_client_secret">
> & { enabled?: boolean };

export interface SsoPreviewGrant {
  tenant_id: string;
  role: string;
  rule_ids: string[];
  source: "rule" | "default";
}

export interface SsoPreviewSkipped {
  tenant_id: string;
  role: string;
  reason: "tenant_unavailable" | "role_unavailable";
}

export interface SsoMappingPreview {
  access: boolean;
  used_default: boolean;
  grants: SsoPreviewGrant[];
  skipped: SsoPreviewSkipped[];
  matched_rule_ids: string[];
}
