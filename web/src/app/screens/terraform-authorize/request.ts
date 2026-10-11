// The login request `terraform login` and `tofu login` open in the browser, checked with the same rules as
// internal/api/terraform_oauth.go (terraformAuthzRequestFromValues). The server checks again on approval; this
// check decides what the page shows and, because denying never reaches the server, is the only thing standing
// between the page and a navigation, so it is strict: when in doubt it refuses.

/** The client id of a login that is not tied to a registry hostname. */
export const CLIENT_ID = "kurra-terraform-cli";
const PORT_LOW = 10000;
const PORT_HIGH = 10010;
const LOOPBACK_HOSTS = new Set(["127.0.0.1", "localhost", "[::1]"]);

export interface AuthorizeRequest {
  redirect_uri: string;
  state: string;
  client_id: string;
  code_challenge: string;
  code_challenge_method: string;
}

export type RequestProblem =
  /** A parameter is absent. */
  | "missing"
  /** The client id is not one this server issues. */
  | "client"
  /** PKCE with S256 is absent or the challenge is too short. */
  | "pkce"
  /** The callback is not plain HTTP on this computer, in the port range the CLI uses. */
  | "callback";

export type CheckedRequest =
  | {
      ok: true;
      request: AuthorizeRequest;
      /** The registry hostname named by the client id, when the login is for one registry. */
      registryHost: string | null;
      /** Where the CLI listens, for display: `localhost:10000`. */
      callbackHost: string;
    }
  | { ok: false; problem: RequestProblem };

/** The registry hostname a client id names, or null for the bare client id; undefined when it is not ours. */
export function clientRegistryHost(
  clientId: string,
): string | null | undefined {
  if (clientId === CLIENT_ID) return null;
  const prefix = `${CLIENT_ID}:`;
  if (!clientId.startsWith(prefix)) return undefined;
  const host = clientId.slice(prefix.length);
  if (
    host === "" ||
    host.length > 253 ||
    host !== host.toLowerCase() ||
    /[/?#\s]/.test(host)
  ) {
    return undefined;
  }
  return host;
}

/**
 * The parsed callback when `raw` is plain HTTP to this computer on the CLI's port range, else null. Anything a
 * browser could read as a different host (userinfo, backslashes, whitespace, a missing port) is refused.
 */
export function parseCallback(raw: string): URL | null {
  if (!/^http:\/\/[^\s\\]+$/.test(raw)) return null;
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return null;
  }
  if (url.protocol !== "http:" || url.username !== "" || url.password !== "") {
    return null;
  }
  if (!LOOPBACK_HOSTS.has(url.hostname) || url.port === "") return null;
  const port = Number(url.port);
  if (!Number.isInteger(port) || port < PORT_LOW || port > PORT_HIGH) {
    return null;
  }
  return url;
}

export function checkRequest(raw: AuthorizeRequest): CheckedRequest {
  if (
    !raw.redirect_uri ||
    !raw.state ||
    !raw.client_id ||
    !raw.code_challenge ||
    !raw.code_challenge_method
  ) {
    return { ok: false, problem: "missing" };
  }
  const registryHost = clientRegistryHost(raw.client_id);
  if (registryHost === undefined) return { ok: false, problem: "client" };
  if (raw.code_challenge_method !== "S256" || raw.code_challenge.length < 43) {
    return { ok: false, problem: "pkce" };
  }
  const callback = parseCallback(raw.redirect_uri);
  if (!callback) return { ok: false, problem: "callback" };
  return {
    ok: true,
    request: raw,
    registryHost,
    callbackHost: callback.host,
  };
}

/**
 * The address to send the browser to after the person approved: the server's answer, but only when it is a
 * valid callback to the very same listener the request named. Null means do not navigate.
 */
export function approvedTarget(
  request: AuthorizeRequest,
  answer: unknown,
): string | null {
  if (typeof answer !== "string") return null;
  const sent = parseCallback(request.redirect_uri);
  const got = parseCallback(answer);
  if (!sent || !got) return null;
  if (got.origin !== sent.origin || got.pathname !== sent.pathname) return null;
  return got.toString();
}

/** The address to send the browser to when the person denied: the callback with `error=access_denied` and the state. */
export function deniedTarget(request: AuthorizeRequest): string | null {
  const url = parseCallback(request.redirect_uri);
  if (!url) return null;
  url.searchParams.set("error", "access_denied");
  url.searchParams.set("state", request.state);
  return url.toString();
}
