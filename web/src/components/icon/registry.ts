// The ONE module that imports lucide-react (ICN-11, lint: kurra/icon-registry). Named imports
// only, one meaning per entry, no dynamic string lookup. Adding a glyph: see ICN-12 checklist in
// the component contracts (look in lucide first; custom glyphs are 24-unit owned paths).
import {
  Archive,
  ArrowLeft,
  ArrowUpDown,
  Box,
  Building2,
  Calendar,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  CircleCheck,
  CircleSlash,
  Clock,
  Copy,
  CreditCard,
  Download,
  Ellipsis,
  ExternalLink,
  Eye,
  EyeOff,
  Flame,
  FlipHorizontal2,
  Funnel,
  Globe,
  GripVertical,
  Info,
  KeyRound,
  List,
  ListTree,
  LoaderCircle,
  Lock,
  LogOut,
  Menu,
  Minus,
  Moon,
  OctagonAlert,
  Package,
  Pencil,
  Plus,
  RotateCw,
  Search,
  Server,
  Settings,
  ShieldCheck,
  Signal,
  SignalHigh,
  SignalLow,
  SignalMedium,
  SignalZero,
  SquarePause,
  Sun,
  Table,
  Terminal,
  Trash2,
  TriangleAlert,
  Undo2,
  Upload,
  UserRound,
  WrapText,
  X,
  type LucideIcon,
} from "lucide-react";

export type UiIconName =
  | "arrow-left"
  | "attention"
  | "billing"
  | "calendar"
  | "check"
  | "chevron-down"
  | "chevron-left"
  | "chevron-right"
  | "chevron-up"
  | "clock"
  | "close"
  | "copy"
  | "cube"
  | "delete"
  | "download"
  | "edit"
  | "error"
  | "exploited"
  | "external-link"
  | "eye"
  | "eye-off"
  | "filter"
  | "globe"
  | "grip"
  | "hosted"
  | "info"
  | "key"
  | "likelihood-elevated"
  | "likelihood-higher"
  | "likelihood-highest"
  | "likelihood-lower"
  | "likelihood-lowest"
  | "list"
  | "lock"
  | "menu"
  | "minus"
  | "mirror"
  | "moon"
  | "more"
  | "octagon-stop"
  | "package"
  | "plus"
  | "retry"
  | "search"
  | "settings"
  | "sign-out"
  | "sort"
  | "spinner"
  | "sun"
  | "table"
  | "terminal"
  | "tree"
  | "undo"
  | "upload"
  | "warning"
  | "wrap";

export type SectionIconName =
  | "section-search"
  | "section-registry"
  | "section-access"
  | "section-compliance"
  | "section-organization";

export type IconName = UiIconName | SectionIconName;

export type IconVerdict = "allowed" | "quarantined" | "blocked";

export type RegistryEntry = {
  component: LucideIcon;
  /** ICN-11: the single meaning this glyph carries. */
  meaning: string;
  /** Names that intentionally share a glyph with another entry (ICN-11 alias rule). */
  aliasOf?: IconName;
};

export const REGISTRY: Record<IconName, RegistryEntry> = {
  "arrow-left": { component: ArrowLeft, meaning: "go back" },
  attention: {
    component: SquarePause,
    meaning: "items need attention (count badge)",
  },
  calendar: { component: Calendar, meaning: "a date" },
  check: { component: Check, meaning: "confirmed or selected" },
  "chevron-down": { component: ChevronDown, meaning: "expand, or open a menu" },
  "chevron-left": {
    component: ChevronLeft,
    meaning: "previous, or collapse toward the start",
  },
  "chevron-right": { component: ChevronRight, meaning: "next, or drill in" },
  "chevron-up": {
    component: ChevronUp,
    meaning: "collapse, or sorted ascending",
  },
  clock: { component: Clock, meaning: "time or recency" },
  close: { component: X, meaning: "dismiss or remove" },
  copy: { component: Copy, meaning: "copy to the clipboard" },
  cube: { component: Box, meaning: "an empty collection (empty-state glyph)" },
  delete: { component: Trash2, meaning: "delete" },
  download: { component: Download, meaning: "download a file" },
  edit: { component: Pencil, meaning: "edit" },
  error: { component: OctagonAlert, meaning: "error marker beside text" },
  exploited: {
    component: Flame,
    meaning: "known exploited in the wild (CISA KEV)",
  },
  "external-link": { component: ExternalLink, meaning: "opens elsewhere" },
  eye: { component: Eye, meaning: "reveal a hidden value" },
  "eye-off": { component: EyeOff, meaning: "hide a revealed value" },
  filter: { component: Funnel, meaning: "filter a list" },
  globe: {
    component: Globe,
    meaning: "a public registry, or the public internet",
  },
  grip: { component: GripVertical, meaning: "drag handle" },
  hosted: {
    component: Server,
    meaning: "a hosted registry, which stores what a team publishes",
  },
  info: { component: Info, meaning: "neutral information" },
  key: { component: KeyRound, meaning: "credential or key" },
  "likelihood-highest": {
    component: Signal,
    meaning: "exploit likelihood, top tier",
  },
  "likelihood-higher": {
    component: SignalHigh,
    meaning: "exploit likelihood, second tier",
  },
  "likelihood-elevated": {
    component: SignalMedium,
    meaning: "exploit likelihood, middle tier",
  },
  "likelihood-lower": {
    component: SignalLow,
    meaning: "exploit likelihood, fourth tier",
  },
  "likelihood-lowest": {
    component: SignalZero,
    meaning: "exploit likelihood, bottom tier",
  },
  list: { component: List, meaning: "list view" },
  lock: { component: Lock, meaning: "locked or read-only by permission" },
  menu: { component: Menu, meaning: "open the navigation menu" },
  minus: { component: Minus, meaning: "decrease, or indeterminate" },
  mirror: {
    component: FlipHorizontal2,
    meaning: "a mirror, a registry that caches an upstream",
  },
  more: { component: Ellipsis, meaning: "overflow actions" },
  "octagon-stop": {
    component: OctagonAlert,
    meaning: "limit reached or job failed",
    aliasOf: "error",
  },
  package: {
    component: Package,
    meaning: "generic package, and the unknown-ecosystem fallback",
  },
  plus: { component: Plus, meaning: "add or increase" },
  retry: { component: RotateCw, meaning: "retry a failed action" },
  search: { component: Search, meaning: "search" },
  sort: { component: ArrowUpDown, meaning: "sortable column" },
  spinner: {
    component: LoaderCircle,
    meaning: "busy (static here; loading-indicator rotates it)",
  },
  table: { component: Table, meaning: "table view" },
  terminal: { component: Terminal, meaning: "command or shell" },
  tree: { component: ListTree, meaning: "tree view or hierarchy" },
  undo: { component: Undo2, meaning: "undo or reset to the inherited value" },
  upload: { component: Upload, meaning: "upload a file" },
  warning: {
    component: TriangleAlert,
    meaning: "warning or failure marker beside text",
  },
  wrap: { component: WrapText, meaning: "wrap long lines" },
  billing: { component: CreditCard, meaning: "billing and plans" },
  moon: { component: Moon, meaning: "switch to dark mode" },
  settings: { component: Settings, meaning: "settings" },
  "sign-out": { component: LogOut, meaning: "sign out" },
  sun: { component: Sun, meaning: "switch to light mode" },
  "section-search": {
    component: Search,
    meaning: "the Search section",
    aliasOf: "search",
  },
  "section-registry": { component: Archive, meaning: "the Registry section" },
  "section-access": { component: UserRound, meaning: "the Access section" },
  "section-compliance": {
    component: ShieldCheck,
    meaning: "the Compliance section",
  },
  "section-organization": {
    component: Building2,
    meaning: "the Organization section",
  },
};

/** ICN-07: verdict glyphs are reserved and live apart from `IconName`. */
export const VERDICT_REGISTRY: Record<IconVerdict, RegistryEntry> = {
  allowed: { component: CircleCheck, meaning: "Allowed verdict" },
  quarantined: { component: SquarePause, meaning: "Quarantined verdict" },
  blocked: { component: CircleSlash, meaning: "Blocked verdict" },
};
