import { i18n } from "@lingui/core";
import { Trans, useLingui } from "@lingui/react/macro";
import { plural, t } from "@lingui/core/macro";
import { act, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useLocale } from "./context";
import { createFormat, useFormat } from "./format";
import { numberFormat } from "./intl";
import { LOCALE_STORAGE_KEY } from "./locales";
import { I18nProvider } from "./provider";

// `t` and `<Trans>` are compiled by the Lingui Babel macro configured in vite.config.ts: if that wiring breaks,
// these fail. Explicit ids keep the fixtures independent of the source-text hash.
const loaders = {
  "../../locales/de/app.po": async () => ({
    messages: { "t.greeting": "Hallo Welt", "t.rich": "Hallo <0>Welt</0>" },
  }),
  "../../locales/ar/app.po": async () => ({
    messages: { "t.greeting": "مرحبا" },
  }),
};

function Probe() {
  const { locale, direction, setLocale } = useLocale();
  const { t: tr } = useLingui();
  const format = useFormat();
  return (
    <div>
      <p data-testid="hook">
        {tr({ id: "t.greeting", message: "Hello world" })}
      </p>
      <p data-testid="fn">{t({ id: "t.greeting", message: "Hello world" })}</p>
      <p data-testid="trans">
        <Trans id="t.rich">
          Hello <b>world</b>
        </Trans>
      </p>
      <p data-testid="plural">
        {plural(3, { one: "# file", other: "# files" })}
      </p>
      <p data-testid="number">{format.number(1234567.5)}</p>
      <p data-testid="state">{`${locale}|${direction}`}</p>
      <button onClick={() => void setLocale("de")}>de</button>
      <button onClick={() => void setLocale("ar")}>ar</button>
      <button onClick={() => void setLocale(null)}>reset</button>
    </div>
  );
}

// Node's experimental localStorage global shadows jsdom's, so bring a plain in-memory one.
function memoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() {
      return data.size;
    },
    clear: () => data.clear(),
    getItem: (k) => data.get(k) ?? null,
    key: (i) => [...data.keys()][i] ?? null,
    removeItem: (k) => void data.delete(k),
    setItem: (k, v) => void data.set(k, String(v)),
  };
}

beforeEach(() => {
  vi.stubGlobal("localStorage", memoryStorage());
  document.documentElement.removeAttribute("lang");
  document.documentElement.removeAttribute("dir");
});
afterEach(() => {
  vi.unstubAllGlobals();
  i18n.loadAndActivate({ locale: "en", messages: {} });
});

describe("I18nProvider", () => {
  it("renders the source copy for the source locale with no catalog (the macros compile)", () => {
    render(
      <I18nProvider locale="en" loaders={loaders}>
        <Probe />
      </I18nProvider>,
    );
    expect(screen.getByTestId("hook")).toHaveTextContent("Hello world");
    expect(screen.getByTestId("fn")).toHaveTextContent("Hello world");
    expect(screen.getByTestId("trans")).toHaveTextContent("Hello world");
    expect(screen.getByTestId("plural")).toHaveTextContent("3 files");
    expect(screen.getByTestId("state")).toHaveTextContent("en|ltr");
    expect(document.documentElement).toHaveAttribute("lang", "en");
    expect(document.documentElement).toHaveAttribute("dir", "ltr");
  });

  it("holds the tree behind the fallback until a non-source catalog has loaded", async () => {
    render(
      <I18nProvider locale="de" loaders={loaders} fallback={<p>loading</p>}>
        <Probe />
      </I18nProvider>,
    );
    expect(screen.getByText("loading")).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByTestId("hook")).toHaveTextContent("Hallo Welt"),
    );
    expect(screen.getByTestId("trans")).toHaveTextContent("Hallo Welt");
    expect(screen.getByTestId("number")).toHaveTextContent("1.234.567,5");
    // <html lang> is set in an effect after the catalog's commit.
    await waitFor(() =>
      expect(document.documentElement).toHaveAttribute("lang", "de"),
    );
  });

  it("switches locale without a blank frame, persists the choice, and flips dir for rtl", async () => {
    render(
      <I18nProvider locale="en" loaders={loaders}>
        <Probe />
      </I18nProvider>,
    );
    await act(async () => screen.getByText("ar").click());
    await waitFor(() =>
      expect(screen.getByTestId("state")).toHaveTextContent("ar|rtl"),
    );
    expect(screen.getByTestId("hook")).toHaveTextContent("مرحبا");
    expect(document.documentElement).toHaveAttribute("dir", "rtl");
    expect(localStorage.getItem(LOCALE_STORAGE_KEY)).toBe("ar");

    await act(async () => screen.getByText("reset").click());
    await waitFor(() =>
      expect(screen.getByTestId("state")).toHaveTextContent("en|ltr"),
    );
    expect(localStorage.getItem(LOCALE_STORAGE_KEY)).toBeNull();
  });

  it("keeps the current locale when a catalog fails to load", async () => {
    const broken = {
      "../../locales/de/app.po": async () => {
        throw new Error("network");
      },
    };
    render(
      <I18nProvider locale="en" loaders={broken}>
        <Probe />
      </I18nProvider>,
    );
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    await act(async () => screen.getByText("de").click());
    expect(screen.getByTestId("state")).toHaveTextContent("en|ltr");
    expect(screen.getByTestId("hook")).toHaveTextContent("Hello world");
    expect(warn).toHaveBeenCalledOnce();
    warn.mockRestore();
  });

  it("does not touch <html> when syncDocument is off", () => {
    render(
      <I18nProvider locale="en" loaders={loaders} syncDocument={false}>
        <Probe />
      </I18nProvider>,
    );
    expect(document.documentElement).not.toHaveAttribute("lang");
  });
});

describe("with no provider", () => {
  // `<Trans>` and `useLingui` need the provider (renderWithProviders and the gallery harness mount it); the
  // locale state and the formatters do not, and default to the source locale.
  it("formats and reports state in the source locale", () => {
    function Bare() {
      const { locale, direction } = useLocale();
      return (
        <p>
          {useFormat().number(1234567.5)} {locale} {direction}
        </p>
      );
    }
    render(<Bare />);
    expect(screen.getByText("1,234,567.5 en ltr")).toBeInTheDocument();
  });
});

describe("formatting", () => {
  it("module-level formatters follow the active locale", () => {
    const nf = numberFormat({ maximumFractionDigits: 0 });
    expect(nf.format(1234567)).toBe("1,234,567");
    i18n.loadAndActivate({ locale: "de", messages: {} });
    expect(nf.format(1234567)).toBe("1.234.567");
  });

  it("createFormat covers numbers, lists, plurals and relative time", () => {
    const f = createFormat("en");
    expect(f.compactNumber(12_345)).toBe("12.3K");
    expect(f.list(["a", "b", "c"])).toBe("a, b, and c");
    expect(f.plural(1)).toBe("one");
    expect(f.relativeTime(-3, "day", { numeric: "auto" })).toBe("3 days ago");
    expect(createFormat("ru").plural(2)).toBe("few");
  });
});
