import { describe, expect, it } from "vitest";

import {
  approvedTarget,
  checkRequest,
  clientRegistryHost,
  deniedTarget,
  parseCallback,
  type AuthorizeRequest,
} from "./request";

const challenge = "a".repeat(43);
const valid: AuthorizeRequest = {
  redirect_uri: "http://localhost:10000/callback",
  state: "xyz-state",
  client_id: "kurra-terraform-cli",
  code_challenge: challenge,
  code_challenge_method: "S256",
};

describe("parseCallback", () => {
  it.each([
    "http://localhost:10000/callback",
    "http://127.0.0.1:10010/login",
    "http://[::1]:10005/",
    "http://localhost:10000",
  ])("accepts %s", (raw) => {
    expect(parseCallback(raw)).not.toBeNull();
  });

  it.each([
    ["https scheme", "https://localhost:10000/callback"],
    ["another host", "http://evil.example.com:10000/callback"],
    ["a host that starts like localhost", "http://localhost.evil.com:10000/"],
    ["userinfo naming loopback", "http://localhost:10000@evil.com/"],
    ["userinfo before loopback", "http://evil.com@localhost:10000/"],
    ["a port below the range", "http://localhost:9999/callback"],
    ["a port above the range", "http://localhost:10011/callback"],
    ["no port", "http://localhost/callback"],
    ["a backslash", "http://evil.com\\@localhost:10000/"],
    ["a tab", "http://localhost:10000/\tcallback"],
    ["a newline", "http://localhost:10000/\ncallback"],
    ["a protocol-relative address", "//localhost:10000/callback"],
    ["a javascript address", "javascript:alert(1)"],
    ["an empty value", ""],
  ])("refuses %s", (_name, raw) => {
    expect(parseCallback(raw)).toBeNull();
  });
});

describe("clientRegistryHost", () => {
  it("knows the bare client and a client for a registry host", () => {
    expect(clientRegistryHost("kurra-terraform-cli")).toBeNull();
    expect(clientRegistryHost("kurra-terraform-cli:tf.example.com")).toBe(
      "tf.example.com",
    );
  });

  it.each([
    "other-client",
    "kurra-terraform-cli:",
    "kurra-terraform-cli:Upper.example.com",
    "kurra-terraform-cli:a/b",
    "kurra-terraform-cli:a b",
    `kurra-terraform-cli:${"a".repeat(254)}`,
  ])("refuses %s", (id) => {
    expect(clientRegistryHost(id)).toBeUndefined();
  });
});

describe("checkRequest", () => {
  it("accepts a complete request and names the listener", () => {
    expect(checkRequest(valid)).toMatchObject({
      ok: true,
      registryHost: null,
      callbackHost: "localhost:10000",
    });
  });

  it.each(Object.keys(valid) as (keyof AuthorizeRequest)[])(
    "reports %s missing",
    (key) => {
      expect(checkRequest({ ...valid, [key]: "" })).toEqual({
        ok: false,
        problem: "missing",
      });
    },
  );

  it("refuses an unknown client, plain PKCE and a short challenge", () => {
    expect(checkRequest({ ...valid, client_id: "x" })).toMatchObject({
      problem: "client",
    });
    expect(
      checkRequest({ ...valid, code_challenge_method: "plain" }),
    ).toMatchObject({ problem: "pkce" });
    expect(checkRequest({ ...valid, code_challenge: "short" })).toMatchObject({
      problem: "pkce",
    });
  });

  it("refuses a callback that is not on this computer", () => {
    expect(
      checkRequest({
        ...valid,
        redirect_uri: "http://evil.example.com:10000/",
      }),
    ).toMatchObject({ problem: "callback" });
  });
});

describe("approvedTarget", () => {
  it("accepts the same listener with the code added", () => {
    expect(
      approvedTarget(valid, "http://localhost:10000/callback?code=c&state=s"),
    ).toBe("http://localhost:10000/callback?code=c&state=s");
  });

  it.each([
    "http://evil.example.com:10000/callback?code=c",
    "http://localhost:10001/callback?code=c",
    "http://127.0.0.1:10000/callback?code=c",
    "http://localhost:10000/other?code=c",
    "https://localhost:10000/callback?code=c",
    "//evil.example.com",
    "",
    undefined,
    42,
  ])("refuses %s", (answer) => {
    expect(approvedTarget(valid, answer)).toBeNull();
  });
});

describe("deniedTarget", () => {
  it("adds access_denied and the state to the callback", () => {
    const url = new URL(deniedTarget(valid) ?? "");
    expect(url.origin).toBe("http://localhost:10000");
    expect(url.pathname).toBe("/callback");
    expect(url.searchParams.get("error")).toBe("access_denied");
    expect(url.searchParams.get("state")).toBe("xyz-state");
    expect(url.searchParams.has("code")).toBe(false);
  });

  it("encodes a state that carries special characters", () => {
    const url = new URL(deniedTarget({ ...valid, state: "a&b=c#d" }) ?? "");
    expect(url.searchParams.get("state")).toBe("a&b=c#d");
    expect(url.hash).toBe("");
  });

  it("never builds an address for a callback that is not allowed", () => {
    expect(
      deniedTarget({
        ...valid,
        redirect_uri: "http://evil.example.com:10000/",
      }),
    ).toBeNull();
  });
});
