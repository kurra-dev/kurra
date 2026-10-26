import type { ReactNode } from "react";

import type { FormErrors } from "@/components/create-edit-form";
import { Link } from "@/components/link";

import { APIError } from "../../lib/api";
import type { CreateMessages } from "./create-copy";
import { serverSentence } from "./hostnames-model";
import { isPrivateNetworkRefusal } from "./registry-model";
import { settingName } from "./form-fields";

const SETTINGS_PREFIX = "settings.";

/** The server's refusal of a credential that is not bound to the upstream URL names its allowed upstreams or says "bound". */
const NOT_BOUND = /allowed_upstreams|not bound/i;

export interface ServerErrorCopy {
  m: CreateMessages;
  /** Why a failure happened and what to do, from `useApiErrorCopy()`. */
  reasonOf: (error: unknown) => string;
}

/**
 * A server refusal of a create or an update, on the field it names: a `409` is the slug, a `422`'s details are their fields (a
 * refused `settings.<key>` is that setting's control, and `settings.delivery_mode` is the delivery mode; the
 * private-network refusal of the upstream URL with the rule in words and, when the person may change it, a link to organization
 * settings). A quota refusal and anything unnamed stay in the summary.
 */
export function serverError(
  error: unknown,
  failed: (reason: string) => string,
  allowlistHref: string | undefined,
  { m, reasonOf }: ServerErrorCopy,
): { message: ReactNode; fields?: FormErrors } {
  if (!(error instanceof APIError)) return { message: failed(reasonOf(error)) };
  // A hostname that is held, unverifiable or invalid is the hostname field, in the server's words: they say which DNS record to add.
  const hostnameDetail = error.details?.find((d) => d.field === "hostname");
  if (hostnameDetail && (error.status === 409 || error.status === 422))
    return {
      message: failed(reasonOf(error)),
      fields: { hostname: serverSentence(hostnameDetail.message) },
    };
  if (error.status === 409)
    return { message: failed(reasonOf(error)), fields: { slug: m.slugTaken } };
  if (error.status === 403 && error.code === "quota_exceeded")
    return { message: reasonOf(error) };
  if (error.status === 422 && error.details?.length) {
    const fields: Record<string, ReactNode> = {};
    for (const d of error.details) {
      // A refused setting (`settings.delivery_mode`, ...) goes on its own control, in the server's words.
      if (d.field.startsWith(SETTINGS_PREFIX)) {
        fields[settingName(d.field.slice(SETTINGS_PREFIX.length))] = d.message;
        continue;
      }
      switch (d.field) {
        case "upstream_url":
          if (NOT_BOUND.test(d.message)) {
            fields[d.field] = m.credentialNotBound;
            break;
          }
          fields[d.field] = isPrivateNetworkRefusal(d.message) ? (
            <>
              {m.privateNetwork}{" "}
              {allowlistHref ? (
                <Link href={allowlistHref}>{m.privateNetworkLink}</Link>
              ) : (
                m.privateNetworkPlain
              )}
            </>
          ) : (
            m.upstreamUrlInvalid
          );
          break;
        case "upstream_credential_id":
          fields[d.field] = NOT_BOUND.test(d.message)
            ? m.credentialNotBound
            : m.credentialGone;
          break;
        case "retention_days":
          fields[d.field] = m.retentionInvalid;
          break;
        case "ecosystem":
        case "slug":
        case "display_name":
          // The server's own text for the field: English only, so it has no catalog entry.
          fields[d.field] = d.message;
          break;
      }
    }
    return {
      message: failed(reasonOf(error)),
      ...(Object.keys(fields).length ? { fields } : {}),
    };
  }
  return { message: failed(reasonOf(error)) };
}
