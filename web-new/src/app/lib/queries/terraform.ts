// The browser step of `terraform login` and `tofu login`. Not tenant scoped in the URL: the session's tenant is the
// one the token is minted for (internal/api/terraform_oauth.go).
import { useMutation } from "@tanstack/react-query";

import { request } from "../api";

export interface TerraformAuthorizeInput {
  redirect_uri: string;
  state: string;
  client_id: string;
  code_challenge: string;
  code_challenge_method: string;
}

export const terraformApi = {
  /** Mints the authorization code; the answer is the CLI's callback address with `code` and `state` added. */
  authorize: (input: TerraformAuthorizeInput) =>
    request<{ redirect_uri: string }>(
      "POST",
      "/oauth/terraform/authorize",
      input,
    ),
};

export function useTerraformAuthorize() {
  return useMutation({ mutationFn: terraformApi.authorize });
}
