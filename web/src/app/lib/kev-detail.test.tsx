import { describe, expect, it } from "vitest";

import type { KevEntry } from "@/lib/kev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { KevDetail } from "./kev-detail";

const entry = (over: Partial<KevEntry> = {}): KevEntry => ({
  cve: "CVE-2020-11023",
  vulnerability_name: "JQuery Cross-Site Scripting (XSS) Vulnerability",
  vendor_project: "JQuery",
  product: "JQuery",
  date_added: "2025-01-23",
  due_date: "2025-02-13",
  required_action:
    "Apply mitigations per vendor instructions or discontinue use of the product if mitigations are unavailable.",
  known_ransomware_use: false,
  reference_urls: [
    "https://nvd.nist.gov/vuln/detail/CVE-2020-11023",
    "https://github.com/jquery/jquery/security/advisories/GHSA-jpcq-cgw6-v4j6",
  ],
  ...over,
});

describe("KevDetail", () => {
  it("shows CISA's facts under plain labels", () => {
    const { container } = renderWithProviders(<KevDetail entry={entry()} />);
    for (const text of [
      "CVE-2020-11023",
      "JQuery Cross-Site Scripting (XSS) Vulnerability",
      "JQuery JQuery",
      "Jan 23, 2025",
      "Apply mitigations per vendor instructions",
      "CVE",
      "Vulnerability",
      "On CISA's list since",
      "Required action (CISA)",
    ]) {
      expect(container).toHaveTextContent(text);
    }
  });

  it("labels the due date as CISA's own for US federal agencies", () => {
    const { container } = renderWithProviders(<KevDetail entry={entry()} />);
    expect(container.querySelector("[data-slot=kev-due]")).toHaveTextContent(
      "CISA's due date for US federal agencies: Feb 13, 2025",
    );
  });

  it("leaves out the due date and the ransomware line when there are none", () => {
    const { container } = renderWithProviders(
      <KevDetail entry={entry({ due_date: undefined })} />,
    );
    expect(container.querySelector("[data-slot=kev-due]")).toBeNull();
    expect(container.querySelector("[data-slot=kev-ransomware]")).toBeNull();
  });

  it("says when it is known to be used in ransomware campaigns", () => {
    const { container } = renderWithProviders(
      <KevDetail entry={entry({ known_ransomware_use: true })} />,
    );
    expect(
      container.querySelector("[data-slot=kev-ransomware]"),
    ).toHaveTextContent("Known to be used in ransomware campaigns.");
  });

  it("renders https links as external anchors that show their host and say they leave the site", () => {
    const { container } = renderWithProviders(<KevDetail entry={entry()} />);
    const anchors = [...container.querySelectorAll("[data-slot=kev-links] a")];
    // Each anchor leads with its host; the external-link marker follows as hidden text.
    expect(anchors.map((a) => a.textContent?.split(" ")[0])).toEqual([
      "nvd.nist.gov",
      "github.com",
    ]);
    for (const a of anchors) {
      expect(a.getAttribute("href")).toMatch(/^https:\/\//);
      expect(a.getAttribute("rel")).toContain("noopener");
    }
    expect(container).toHaveTextContent("These links go to other sites.");
  });

  it("never renders a link that is not https, or that carries credentials", () => {
    const { container } = renderWithProviders(
      <KevDetail
        entry={entry({
          reference_urls: [
            "javascript:alert(1)",
            "data:text/html,x",
            "http://insecure.example/x",
            "https://user:pw@evil.example/x",
          ],
        })}
      />,
    );
    expect(container.querySelector("[data-slot=kev-links]")).toBeNull();
    expect(container.querySelector("a")).toBeNull();
  });

  it("does not claim kurra blocks anything or that the action is mandatory", () => {
    const { container } = renderWithProviders(
      <KevDetail entry={entry({ known_ransomware_use: true })} />,
    );
    expect(container.textContent).not.toMatch(/blocked|mandatory|endorse/i);
  });

  it("has no axe violations and no uncatalogued English", async () => {
    const { container, findByText } = renderWithProviders(
      <KevDetail entry={entry({ known_ransomware_use: true })} />,
      { locale: "en-XA" },
    );
    // Nothing renders until the pseudo-locale catalog has loaded.
    await findByText("CVE-2020-11023");
    expect(await axe(container)).toHaveNoViolations();
    // The entry's own text is CISA's and is not translated; everything kurra wrote must be. The date is data too:
    // Intl has no pseudo-locale, so it reads as in English.
    expect(
      untranslatedText(container).filter(
        (s) =>
          !/JQuery|Apply mitigations|CVE-2020|nvd\.nist|github\.com|^[A-Z][a-z]{2} \d{1,2}, \d{4}$/.test(
            s,
          ),
      ),
    ).toEqual([]);
  });
});
