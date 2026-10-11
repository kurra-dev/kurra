/* eslint-disable lingui/no-unlocalized-strings -- browser and operating system names are product names, and the regular expressions match raw header text */
/**
 * A raw User-Agent header as a short "Browser on OS" label. Not a parser: a browser or OS it does not recognise
 * falls back to the raw string rather than a guess. The phrase joining the two comes from the caller.
 */
export function describeUserAgent(
  ua: string,
  unknown: string,
  join: (browser: string, os: string) => string,
) {
  if (!ua) return unknown;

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

  if (browser && os) return join(browser, os);
  return browser ?? os ?? ua;
}
