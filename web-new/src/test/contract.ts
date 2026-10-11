// Checks a test's stubbed API response against the server's published spec (docs/openapi/swagger.json), so a stub
// cannot drift from what the server sends: a missing required field, a value outside an enum, a wrong type and a null
// where the spec does not allow one all fail the test that built the stub, not a user.
import fs from "node:fs";
import path from "node:path";

interface Schema {
  $ref?: string;
  type?: string;
  format?: string;
  enum?: unknown[];
  properties?: Record<string, Schema>;
  required?: string[];
  items?: Schema;
  additionalProperties?: Schema | boolean;
  allOf?: Schema[];
  "x-nullable"?: boolean;
}

let definitions: Record<string, Schema> | undefined;

function spec(): Record<string, Schema> {
  // Tests run from web-new/, next to the repository's docs.
  const file = path.resolve(process.cwd(), "../docs/openapi/swagger.json");
  definitions ??= (
    JSON.parse(fs.readFileSync(file, "utf8")) as {
      definitions: Record<string, Schema>;
    }
  ).definitions;
  return definitions;
}

function check(value: unknown, schema: Schema, path: string, out: string[]) {
  if (schema.$ref) {
    const name = schema.$ref.replace("#/definitions/", "");
    const target = spec()[name];
    if (!target) out.push(`${path}: the spec has no definition ${name}`);
    else check(value, target, path, out);
    return;
  }
  if (value === null) {
    if (!schema["x-nullable"])
      out.push(`${path}: null, but the spec does not allow null`);
    return;
  }
  for (const part of schema.allOf ?? []) check(value, part, path, out);
  if (schema.enum && !schema.enum.includes(value)) {
    out.push(
      `${path}: ${JSON.stringify(value)} is not one of ${schema.enum.map((v) => JSON.stringify(v)).join(", ")}`,
    );
  }
  const type = schema.type ?? (schema.properties ? "object" : undefined);
  switch (type) {
    case "object": {
      if (typeof value !== "object" || Array.isArray(value)) {
        out.push(`${path}: expected an object`);
        return;
      }
      const record = value as Record<string, unknown>;
      for (const key of schema.required ?? []) {
        if (!(key in record))
          out.push(`${path}.${key}: required by the spec, missing`);
      }
      for (const [key, v] of Object.entries(record)) {
        const property = schema.properties?.[key];
        if (property) check(v, property, `${path}.${key}`, out);
        else if (typeof schema.additionalProperties === "object") {
          check(v, schema.additionalProperties, `${path}.${key}`, out);
        }
      }
      return;
    }
    case "array":
      if (!Array.isArray(value)) {
        out.push(`${path}: expected an array`);
        return;
      }
      if (schema.items) {
        value.forEach((v, i) => check(v, schema.items!, `${path}[${i}]`, out));
      }
      return;
    case "string":
      if (typeof value !== "string") out.push(`${path}: expected a string`);
      else if (
        schema.format === "date-time" &&
        Number.isNaN(Date.parse(value))
      ) {
        out.push(`${path}: ${JSON.stringify(value)} is not a date-time`);
      }
      return;
    case "integer":
      if (typeof value !== "number" || !Number.isInteger(value))
        out.push(`${path}: expected an integer`);
      return;
    case "number":
      if (typeof value !== "number") out.push(`${path}: expected a number`);
      return;
    case "boolean":
      if (typeof value !== "boolean") out.push(`${path}: expected a boolean`);
      return;
    default:
  }
}

/** What is wrong with `value` as a `definition` of the spec (for example "internal_api.blockedArtifactResponse"); empty when nothing is. */
export function specErrors(definition: string, value: unknown): string[] {
  const schema = spec()[definition];
  if (!schema) throw new Error(`the spec has no definition ${definition}`);
  const out: string[] = [];
  check(value, schema, definition, out);
  return out;
}

/** Throws, naming each difference, unless `value` is what the spec says `definition` is. */
export function expectMatchesSpec(definition: string, value: unknown) {
  const errors = specErrors(definition, value);
  if (errors.length > 0) {
    throw new Error(
      `a stubbed ${definition} differs from the spec:\n  ${errors.slice(0, 12).join("\n  ")}`,
    );
  }
}

/** A JSON `Response` for a stub, after checking the body against `definition`. */
export function specJson(
  definition: string,
  body: unknown,
  status = 200,
): Response {
  expectMatchesSpec(definition, body);
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}
