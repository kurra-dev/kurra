// The app's view of the API's schemas, generated from docs/openapi by `npm run gen:api`. The types-*.ts files alias
// these and add the shapes only the UI has (filters, view state); nothing else imports api-schema.gen.ts.
//
// A field is required here exactly when the Go struct has no `omitempty` on it (swag runs with --requiredByDefault).
// A Go slice or map that is nil still arrives as `null`; the server fills the ones the console reads.
import type { components } from "./api-schema.gen";

export type Schemas = components["schemas"];
export type Schema<K extends keyof Schemas> = Schemas[K];

/**
 * A runtime list of every value of the string union T, checked at compile time to be complete: adding a value on the
 * server fails the build here instead of leaving a label, filter or icon missing.
 *   export const GATES = allOf<Gate>()(["a", "b"]);
 */
export function allOf<T extends string>() {
  return <const L extends readonly T[]>(
    values: L & ([T] extends [L[number]] ? unknown : never),
  ): L => values;
}

/** A label table with one entry per value of T and no others. */
export type Labeled<T extends string, V> = { readonly [K in T]: V };
