import type { ReactNode } from "react";
import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { I18nProvider } from "@/lib/i18n";

import { useKevMessages } from "./kev.messages";

const wrapper = ({ children }: { children?: ReactNode }) => (
  <I18nProvider syncDocument={false}>{children}</I18nProvider>
);
const messages = () =>
  renderHook(() => useKevMessages(), { wrapper }).result.current;

describe("kev messages", () => {
  it("attributes the claim to CISA", () => {
    const m = messages();
    expect(m.badgeLabel).toBe("Known exploited (CISA)");
    expect(m.tooltip("CVE-2020-11023")).toBe(
      "CISA lists CVE-2020-11023 as exploited in the wild.",
    );
    expect(m.priorityReason).toBe("Listed as exploited in the wild by CISA.");
  });

  it("speaks the catalogue, the CVE and the count", () => {
    const m = messages();
    expect(m.srName("CVE-2020-11023", 0)).toBe(
      "CISA Known Exploited Vulnerabilities list: CVE-2020-11023",
    );
    expect(m.srName("CVE-2020-11023", 2)).toBe(
      "CISA Known Exploited Vulnerabilities list: CVE-2020-11023 and 2 more",
    );
    expect(m.more(2)).toBe("+2");
  });

  it("reads a YYYY-MM-DD date as UTC, so no time zone can shift the day", () => {
    const m = messages();
    expect(m.date("2025-01-23")).toBe("Jan 23, 2025");
    expect(m.date("2025-01-01")).toBe("Jan 1, 2025");
    expect(m.due("2025-02-13")).toBe(
      "CISA's due date for US federal agencies: Feb 13, 2025",
    );
  });

  it("pluralises the trust-row summary and hedges it to the CVE match", () => {
    const m = messages();
    expect(m.summaryCount(1)).toBe(
      "1 advisory has a CVE on CISA's Known Exploited Vulnerabilities list",
    );
    expect(m.summaryCount(3)).toBe(
      "3 advisories have CVEs on CISA's Known Exploited Vulnerabilities list",
    );
  });

  it("names the fields in plain words, and softens the action CISA asks for", () => {
    const m = messages();
    expect(m.labelCve).toBe("CVE");
    expect(m.labelVulnerability).toBe("Vulnerability");
    expect(m.labelAdded).toBe("On CISA's list since");
    expect(m.labelAction).toBe("Required action (CISA)");
    expect(m.vendorProduct("JQuery", "JQuery")).toBe("JQuery JQuery");
    expect(m.columnHeader).toBe("Exploit signals");
  });

  it("never says blocked or attack, and never implies endorsement", () => {
    const m = messages();
    const all = [
      m.badgeLabel,
      m.more(1),
      m.srName("CVE-1-1", 1),
      m.tooltip("CVE-1-1"),
      m.labelCve,
      m.labelVulnerability,
      m.labelAdded,
      m.labelAction,
      m.ransomware,
      m.due("2025-02-13"),
      m.linksLabel,
      m.linksThirdParty,
      m.priorityReason,
      m.perAdvisoryHint,
      m.columnHeader,
      m.summaryCount(1),
      m.summaryCount(2),
    ].join(" ");
    expect(all).not.toMatch(/block|attack|endorse|mandatory/i);
  });
});
