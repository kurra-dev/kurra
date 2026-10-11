import { useMemo, useState } from "react";

import {
  Combobox,
  ComboboxContent,
  ComboboxField,
  ComboboxInput,
  ComboboxItem,
} from "@/components/combobox";
import { supportedZones } from "@/components/datetime-picker";
import { Panel, PanelBody } from "@/components/panel";
import { SegmentedControl } from "@/components/segmented-control";
import {
  SettingsRow,
  SettingsRowControl,
  SettingsRowDescription,
  SettingsRowGroup,
  SettingsRowLabel,
} from "@/components/settings-row";
import { useAnnounce } from "@/hooks";
import {
  detectedLocales,
  languageName,
  matchLocale,
  readStoredLocale,
  resolveLocale,
  useLocale,
} from "@/lib/i18n";

import { useTheme, type ThemePreference } from "../../layout/theme";
import { browserTimeZone } from "../../lib/time";
import { useAccountMessages } from "./account.messages";
import { languageAnnouncement } from "./language-announcement";

const BROWSER_LANGUAGE = "browser";

const MAX_ZONE_ROWS = 50;
const noop = () => undefined;

/**
 * The per-browser preferences: theme, time zone and language. Each applies the moment it changes, so there is no
 * Save button and no unsaved state (SET-01); the result is announced instead. They live in this browser's storage
 * (the API has no per-person preference to keep them in), which the descriptions say.
 */
export function Appearance({
  zone,
  onZoneChange,
}: {
  zone: string;
  onZoneChange: (zone: string) => void;
}) {
  const t = useAccountMessages();
  const announce = useAnnounce();
  const { preference, setPreference } = useTheme();
  const { selectable, setLocale } = useLocale();
  // "Browser language" (no saved choice) or one of the languages on offer.
  const [language, setLanguage] = useState<string>(() => {
    const stored = readStoredLocale();
    return (stored && matchLocale(stored, selectable)) || BROWSER_LANGUAGE;
  });
  const browserLanguage = languageName(
    resolveLocale({ supported: selectable, detected: detectedLocales() }),
  );
  const THEMES: readonly { value: ThemePreference; label: string }[] = [
    { value: "light", label: t.themeLight },
    { value: "dark", label: t.themeDark },
    { value: "system", label: t.themeSystem },
  ];
  const zoneName = (value: string) =>
    value === "local"
      ? t.zoneLocalLabel(browserTimeZone())
      : value === "utc"
        ? t.zoneUtcLabel
        : value;
  // Local, UTC, then every IANA zone the browser knows. The list is too long to render whole (CMB-05), so the
  // input filters it here and hands the combobox the first page and the match count.
  const all = useMemo(
    () => [
      {
        value: "local",
        label: t.zoneLocalLabel(browserTimeZone()),
        keywords: ["local", "browser"],
      },
      { value: "utc", label: t.zoneUtcLabel, keywords: ["utc", "gmt"] },
      ...supportedZones()
        .filter((z) => z !== "UTC")
        .map((z) => ({
          value: z,
          label: z,
          keywords: [z.replaceAll("_", " ")],
        })),
    ],
    [t],
  );
  const [query, setQuery] = useState("");
  // Under two characters the list is unfiltered, as the combobox expects of a remote list.
  const term = query.trim().length < 2 ? "" : query.trim().toLowerCase();
  const matches = useMemo(
    () =>
      term === ""
        ? all
        : all.filter(
            (z) =>
              z.label.toLowerCase().includes(term) ||
              z.keywords.some((k) => k.toLowerCase().includes(term)),
          ),
    [all, term],
  );
  // The chosen zone is always among the rows, so the input can show its name.
  const shown = useMemo(() => {
    const page = matches.slice(0, MAX_ZONE_ROWS);
    const chosen = all.find((z) => z.value === zone);
    return chosen && !page.includes(chosen)
      ? [chosen, ...page.slice(0, -1)]
      : page;
  }, [matches, all, zone]);

  return (
    <Panel
      variant="flush"
      aria-label={t.appearanceLabel}
      data-slot="account-appearance"
    >
      <PanelBody>
        <SettingsRowGroup apply="immediate">
          <SettingsRow label={t.themeLabel} apply="immediate">
            <SettingsRowLabel />
            <SettingsRowDescription>
              {t.themeDescription}
            </SettingsRowDescription>
            <SettingsRowControl>
              {({ readOnly, id, ...rest }) => {
                void readOnly;
                void id;
                return (
                  <SegmentedControl
                    {...rest}
                    aria-label={t.themeControlLabel}
                    value={preference}
                    onValueChange={(next) => {
                      const choice = THEMES.find((x) => x.value === next);
                      if (!choice) return;
                      setPreference(choice.value);
                      announce(t.themeAnnouncement(choice.label), {
                        politeness: "polite",
                        key: "account:theme",
                      });
                    }}
                    options={[THEMES[0]!, THEMES[1]!, THEMES[2]!]}
                  />
                );
              }}
            </SettingsRowControl>
          </SettingsRow>
          <SettingsRow label={t.zoneLabel} apply="immediate">
            <SettingsRowLabel />
            <SettingsRowDescription>{t.zoneDescription}</SettingsRowDescription>
            <SettingsRowControl>
              {({ readOnly, unavailable, ref, id, ...rest }) => {
                void readOnly;
                void unavailable;
                return (
                  <Combobox
                    ref={ref}
                    variant="remote"
                    fieldName={t.zoneLabel}
                    value={zone}
                    onQueryChange={setQuery}
                    onSearch={noop}
                    resultsFor={term}
                    total={matches.length}
                    onValueChange={(next) => {
                      if (!next) return;
                      onZoneChange(next);
                      announce(t.zoneAnnouncement(zoneName(next)), {
                        politeness: "polite",
                        key: "account:zone",
                      });
                    }}
                  >
                    <ComboboxField>
                      <ComboboxInput
                        {...rest}
                        id={id}
                        aria-label={t.zoneLabel}
                        placeholder={t.zonePlaceholder}
                      />
                    </ComboboxField>
                    <ComboboxContent>
                      {shown.map((z) => (
                        <ComboboxItem
                          key={z.value}
                          value={z.value}
                          label={z.label}
                          keywords={z.keywords}
                        />
                      ))}
                    </ComboboxContent>
                  </Combobox>
                );
              }}
            </SettingsRowControl>
          </SettingsRow>
          <SettingsRow label={t.languageLabel} apply="immediate">
            <SettingsRowLabel />
            <SettingsRowDescription>
              {t.languageDescription}
            </SettingsRowDescription>
            <SettingsRowControl>
              {({ readOnly, unavailable, ref, id, ...rest }) => {
                void readOnly;
                void unavailable;
                return (
                  <Combobox
                    ref={ref}
                    fieldName={t.languageLabel}
                    value={language}
                    onValueChange={(next) => {
                      if (!next) return;
                      setLanguage(next);
                      const name =
                        next === BROWSER_LANGUAGE
                          ? browserLanguage
                          : languageName(next);
                      void setLocale(next === BROWSER_LANGUAGE ? null : next).then(
                        () =>
                          announce(languageAnnouncement(name), {
                            politeness: "polite",
                            key: "account:language",
                          }),
                      );
                    }}
                  >
                    <ComboboxField>
                      <ComboboxInput
                        {...rest}
                        id={id}
                        aria-label={t.languageLabel}
                        placeholder={t.languagePlaceholder}
                      />
                    </ComboboxField>
                    <ComboboxContent>
                      <ComboboxItem
                        value={BROWSER_LANGUAGE}
                        label={t.languageBrowserLabel(browserLanguage)}
                        keywords={["browser", "device", "automatic"]}
                      />
                      {selectable.map((code) => (
                        <ComboboxItem
                          key={code}
                          value={code}
                          label={languageName(code)}
                        />
                      ))}
                    </ComboboxContent>
                  </Combobox>
                );
              }}
            </SettingsRowControl>
          </SettingsRow>
        </SettingsRowGroup>
      </PanelBody>
    </Panel>
  );
}
