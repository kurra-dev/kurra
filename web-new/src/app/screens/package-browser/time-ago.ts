import { relativeTimeMessages } from "./package-browser.messages";

export function timeAgo(iso: string, now = Date.now()): string {
  const seconds = Math.max(0, (now - new Date(iso).getTime()) / 1000);
  const m = relativeTimeMessages;
  if (seconds < 60) return m.justNow;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return m.minutes(minutes);
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return m.hours(hours);
  return m.days(Math.floor(hours / 24));
}
