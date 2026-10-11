/**
 * The shape of a request body the client builds from a generated request schema. The server's request structs carry no
 * `omitempty`, so the schema marks every field required; the handler only insists on some. `Body<S, "a" | "b">` keeps
 * those fields required and makes the rest optional.
 */
export type Body<S, Required extends keyof S = never> = Partial<S> &
  Pick<S, Required>;
