import { useCallback } from "react";
import { useLingui } from "@lingui/react/macro";

import { APIError } from "./api";

export type ApiErrorCopy = {
  /** Why it failed and what to do next, written from the stable error code. Safe to show as primary text. */
  reason: string;
  /** The server's own message. Show it only as secondary detail, never as the main text. */
  detail?: string;
  /** Field-level problems from a validation error. */
  fields?: { field: string; message: string }[];
};

// The server message adds nothing for these: it is a fixed generic string.
const GENERIC_MESSAGE = new Set(["internal_error", "unauthorized"]);

/**
 * Turns an API failure into copy. Screens write the title ("Couldn't load packages") and use this for the body, so
 * the same failure reads the same everywhere. Codes are the fixed set in internal/api/errors.go.
 */
export function useApiErrorCopy(): (error: unknown) => ApiErrorCopy {
  const { t } = useLingui();
  return useCallback(
    (error) => {
      if (!(error instanceof APIError)) {
        return {
          reason: t({
            id: "api-error.network",
            message:
              "The request failed before kurra answered. Check your connection, then try again.",
            comment:
              "Shown when a request fails before the server answers, for example when the device is offline.",
          }),
        };
      }
      const detail =
        error.message && !GENERIC_MESSAGE.has(error.code)
          ? error.message
          : undefined;
      const fields = error.details?.length ? error.details : undefined;
      const reason = (() => {
        switch (error.code) {
          case "unauthorized":
            return t({
              id: "api-error.unauthorized",
              message: "Your session has ended. Sign in again to continue.",
            });
          case "forbidden":
            return t({
              id: "api-error.forbidden",
              message:
                "You don't have permission to do this. Ask an administrator for access.",
            });
          case "permission_escalation":
            return t({
              id: "api-error.permission-escalation",
              message:
                "A role can't grant a permission that you don't have. Remove it from the role, or ask an administrator for it.",
            });
          case "quota_exceeded":
            return t({
              id: "api-error.quota-exceeded",
              message:
                "Your plan doesn't include this, or its limit is reached. Ask an organization owner about your plan.",
              comment:
                "The API uses one error code for a plan that lacks a feature and for a plan limit that is used up.",
            });
          case "not_found":
            return t({
              id: "api-error.not-found",
              message:
                "It doesn't exist, or you don't have access to it. Go back and try again.",
            });
          case "conflict":
            return t({
              id: "api-error.conflict",
              message:
                "It conflicts with something that already exists. Change the values, then try again.",
            });
          case "validation_error":
            return t({
              id: "api-error.validation",
              message:
                "Some values aren't valid. Correct them, then try again.",
            });
          case "bad_request":
            return t({
              id: "api-error.bad-request",
              message:
                "kurra couldn't read the request. Reload the page, then try again.",
            });
          case "rate_limited":
            return t({
              id: "api-error.rate-limited",
              message:
                "Your tenant has reached its request limit. Wait a moment, then try again.",
            });
          case "bucket_not_configured":
            return t({
              id: "api-error.bucket-not-configured",
              message:
                "This tenant has no object storage yet, so nothing can be fetched or published. Ask a tenant admin to set it up.",
              comment:
                "Shown when a request needs the tenant's object storage and the tenant has none. Object storage is the tenant's S3-compatible bucket.",
            });
          case "not_implemented":
            return t({
              id: "api-error.not-implemented",
              message: "This kurra deployment can't do that.",
            });
          case "bad_gateway":
            return t({
              id: "api-error.bad-gateway",
              message:
                "The upstream didn't respond correctly. Try again in a few minutes.",
            });
          case "internal_error":
            return t({
              id: "api-error.internal",
              message: "Something went wrong on the server. Try again.",
            });
          default:
            return t({
              id: "api-error.unknown",
              message: "Something went wrong. Try again.",
            });
        }
      })();
      return { reason, detail, fields };
    },
    [t],
  );
}
