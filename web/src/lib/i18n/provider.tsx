import { i18n } from "@lingui/core";
import { I18nProvider as LinguiProvider } from "@lingui/react";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";

import "./compiler";
import {
  discoverLocales,
  loadMessages,
  supportedLocales,
  type CatalogLoaders,
} from "./catalogs";
import { LocaleContext, type LocaleState } from "./context";
import { directionOf, PSEUDO_LOCALE, SOURCE_LOCALE } from "./locales";
import {
  detectedLocales,
  matchLocale,
  readStoredLocale,
  resolveLocale,
  writeStoredLocale,
} from "./resolve";

export type I18nProviderProps = {
  children: ReactNode;
  /** Forces a locale for this mount (a `?locale=` override, a test, the gallery); it is not saved. */
  locale?: string;
  /** Rendered until the first locale's catalogs have loaded. Nothing for the source locale, which loads synchronously. */
  fallback?: ReactNode;
  /** Catalog loaders; defaults to the files in src/locales. Tests inject their own. */
  loaders?: CatalogLoaders;
  /** Applies `lang` and `dir` to <html> (default). Off for providers nested in a test or a preview frame. */
  syncDocument?: boolean;
};

// Lingui's global `i18n` is what the `t` macro reads, so there is exactly one and the provider drives it.
function activate(locale: string, messages: Record<string, unknown>) {
  i18n.loadAndActivate({ locale, messages: messages as never });
}

function initial(
  forced: string | undefined,
  supported: readonly string[],
): string {
  if (forced) return matchLocale(forced, supported) ?? SOURCE_LOCALE;
  return resolveLocale({
    supported,
    stored: readStoredLocale(),
    detected: detectedLocales(),
  });
}

export function I18nProvider({
  children,
  locale: forced,
  fallback = null,
  loaders,
  syncDocument = true,
}: I18nProviderProps) {
  // Injected loaders define their own locale set; otherwise it is whatever is in src/locales.
  const supported = useMemo(
    () => (loaders ? discoverLocales(Object.keys(loaders)) : supportedLocales),
    [loaders],
  );
  const [locale, setActive] = useState<string>(() => {
    const wanted = initial(forced, supported);
    // The source locale needs no catalog: activate it before the first render so `t` never sees an empty i18n.
    if (wanted === SOURCE_LOCALE) activate(SOURCE_LOCALE, {});
    return wanted === SOURCE_LOCALE ? SOURCE_LOCALE : "";
  });
  const wantedRef = useRef(forced ? initial(forced, supported) : null);

  const load = useCallback(
    async (next: string) => {
      wantedRef.current = next;
      let messages: Record<string, unknown> = {};
      try {
        messages =
          next === SOURCE_LOCALE ? {} : await loadMessages(next, loaders);
      } catch (error) {
        console.warn(
          `i18n: could not load "${next}", staying on the previous locale.`,
          error,
        );
        return;
      }
      if (wantedRef.current !== next) return; // a later request won
      activate(next, messages);
      setActive(next);
    },
    [loaders],
  );

  // First load for a non-source locale, and a forced locale changing.
  useEffect(() => {
    const wanted = initial(forced, supported);
    if (wanted !== locale) void load(wanted);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only the forced prop restarts a load
  }, [forced]);

  const setLocale = useCallback(
    async (next: string | null) => {
      writeStoredLocale(next);
      await load(
        next
          ? (matchLocale(next, supported) ?? SOURCE_LOCALE)
          : resolveLocale({ supported, detected: detectedLocales() }),
      );
    },
    [load, supported],
  );

  useEffect(() => {
    if (!syncDocument || !locale) return;
    document.documentElement.lang = locale;
    document.documentElement.dir = directionOf(locale);
  }, [locale, syncDocument]);

  const value = useMemo<LocaleState>(
    () => ({
      locale: locale || SOURCE_LOCALE,
      direction: directionOf(locale || SOURCE_LOCALE),
      selectable: supported.filter((l) => l !== PSEUDO_LOCALE),
      setLocale,
    }),
    [locale, setLocale, supported],
  );

  if (!locale) return <>{fallback}</>;
  return (
    <LocaleContext.Provider value={value}>
      <LinguiProvider i18n={i18n}>{children}</LinguiProvider>
    </LocaleContext.Provider>
  );
}
