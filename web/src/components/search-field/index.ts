export { SearchField, SearchTrigger, SearchHighlight } from "./search-field";
export type {
  SearchFieldProps,
  SearchTriggerProps,
  SearchHighlightProps,
} from "./search-field";
export { normalizeSearchQuery, foldSearchQuery } from "./search-field.query";
export { searchFieldVariants } from "./search-field.variants";
export type { SearchFieldVariants } from "./search-field.variants";
export { useSearchFieldMessages } from "./search-field.messages";
export type { SearchFieldMessages } from "./search-field.messages";
export type SearchFieldVariant = "section" | "filter";
