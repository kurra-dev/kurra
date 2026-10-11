// Hosted registries: reserved names (a hosted registry's own name patterns, registries:admin) and the tenant's ever-hosted
// record (names mirrors refuse to serve). Endpoints: internal/api/registry_reservations.go and ever_hosted.go.
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { APIError, request } from "../api";
import type {
  EverHostedName,
  Reservation,
  ReservationResult,
} from "../types-registries";
import { readAll, registryKeys, tenantPath } from "./registries";

const reservationsPath = (tenantId: string, registryId: string) =>
  tenantPath(
    tenantId,
    `registries/${encodeURIComponent(registryId)}/reservations`,
  );

export const hostedKeys = {
  reservations: (tenantId: string, registryId: string) =>
    ["registries", tenantId, "reservations", registryId] as const,
  everHosted: (tenantId: string) => ["ever-hosted", tenantId] as const,
};

export const hostedApi = {
  reservations: (tenantId: string, registryId: string, signal?: AbortSignal) =>
    request<{ data: Reservation[]; strict_mode: boolean }>(
      "GET",
      reservationsPath(tenantId, registryId),
      undefined,
      { signal },
    ),
  reserve: (
    tenantId: string,
    registryId: string,
    body: { pattern: string; shadow_public_override?: boolean },
  ) =>
    request<ReservationResult>(
      "POST",
      reservationsPath(tenantId, registryId),
      body,
    ),
  unreserve: (tenantId: string, registryId: string, id: string) =>
    request<void>(
      "DELETE",
      `${reservationsPath(tenantId, registryId)}/${encodeURIComponent(id)}`,
    ),
  everHosted: (tenantId: string, signal?: AbortSignal) =>
    readAll<EverHostedName>(tenantPath(tenantId, "ever-hosted"), signal),
  /** 204 when every version is purged, or when `confirm` is true; else a 409 asking for confirmation. */
  release: (
    tenantId: string,
    name: { ecosystem: string; name: string },
    confirm: boolean,
  ) =>
    request<void>(
      "DELETE",
      tenantPath(
        tenantId,
        `ever-hosted?ecosystem=${encodeURIComponent(name.ecosystem)}&name=${encodeURIComponent(name.name)}${confirm ? "&confirm=true" : ""}`,
      ),
    ),
};

/** Whether `error` is the "versions may still be hosted, pass confirm" refusal of a release. */
export const needsConfirm = (error: unknown) =>
  error instanceof APIError &&
  error.status === 409 &&
  !!error.details?.some((d) => d.field === "confirm");

/** A hosted registry's reserved name patterns. */
export const reservationsOptions = (tenantId: string, registryId: string) =>
  queryOptions({
    queryKey: hostedKeys.reservations(tenantId, registryId),
    queryFn: ({ signal }) =>
      hostedApi.reservations(tenantId, registryId, signal),
    retry: false,
  });

export function useReservations(
  tenantId: string,
  registryId: string,
  enabled: boolean,
) {
  return useQuery({ ...reservationsOptions(tenantId, registryId), enabled });
}

export function useReserveName(tenantId: string, registryId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: { pattern: string; shadow_public_override?: boolean }) =>
      hostedApi.reserve(tenantId, registryId, body),
    onSuccess: () =>
      client.invalidateQueries({
        queryKey: hostedKeys.reservations(tenantId, registryId),
      }),
  });
}

export function useUnreserveName(tenantId: string, registryId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => hostedApi.unreserve(tenantId, registryId, id),
    onSuccess: () =>
      client.invalidateQueries({
        queryKey: hostedKeys.reservations(tenantId, registryId),
      }),
  });
}

/** The names mirrors refuse to serve because the tenant hosted them. */
export const everHostedOptions = (tenantId: string) =>
  queryOptions({
    queryKey: hostedKeys.everHosted(tenantId),
    queryFn: ({ signal }) => hostedApi.everHosted(tenantId, signal),
  });

export function useEverHosted(tenantId: string, enabled: boolean) {
  return useQuery({ ...everHostedOptions(tenantId), enabled });
}

export function useReleaseEverHosted(tenantId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (v: { ecosystem: string; name: string; confirm: boolean }) =>
      hostedApi.release(tenantId, v, v.confirm),
    onSuccess: () =>
      Promise.all([
        client.invalidateQueries({ queryKey: hostedKeys.everHosted(tenantId) }),
        client.invalidateQueries({ queryKey: registryKeys.all(tenantId) }),
      ]),
  });
}
