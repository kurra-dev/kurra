// describeUserAgent turns a raw User-Agent header (session.Session.
// UserAgent — whatever the browser sent, verbatim) into a short "Browser
// on OS" label for the Account screen's Active sessions card, matching
// Account.dc.html's "Chrome on macOS" style. Deliberately not a full UA
// parser (no new dependency for this one screen) — a browser/OS pair
// this doesn't recognize falls back to the raw string rather than
// guessing, same "don't fabricate what we can't really know" posture as
// leaving location off entirely (no geolocation capability exists).
export function describeUserAgent(ua: string): string {
  if (!ua) return "Unknown device";

  let browser: string | null = null;
  if (/edg\//i.test(ua)) browser = "Edge";
  else if (/opr\/|opera/i.test(ua)) browser = "Opera";
  else if (/firefox\//i.test(ua)) browser = "Firefox";
  else if (/chrome\//i.test(ua) && !/chromium/i.test(ua)) browser = "Chrome";
  else if (/crios\//i.test(ua)) browser = "Chrome";
  else if (/fxios\//i.test(ua)) browser = "Firefox";
  else if (/safari\//i.test(ua) && /version\//i.test(ua)) browser = "Safari";

  let os: string | null = null;
  if (/windows/i.test(ua)) os = "Windows";
  else if (/iphone|ipad|ipod/i.test(ua)) os = "iOS";
  else if (/mac os x|macintosh/i.test(ua)) os = "macOS";
  else if (/android/i.test(ua)) os = "Android";
  else if (/linux/i.test(ua)) os = "Linux";

  if (browser && os) return `${browser} on ${os}`;
  if (browser) return browser;
  if (os) return os;
  return ua;
}
