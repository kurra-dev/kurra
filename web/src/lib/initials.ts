// initialsFromEmail derives a two-letter avatar label from an email
// address — the only identity field TenantUser carries (no display name,
// no avatar_url; those exist on the GitHub-authenticated `me` shape, not
// a directory-added or invited user). Splits the local-part on the
// separators people actually use in an email handle (first.last,
// first_last, first-last) and takes each half's first letter; falls back
// to the local-part's first two characters when there's no separator.
export function initialsFromEmail(email: string): string {
  const local = email.split("@")[0] || email;
  const [first, second] = local.split(/[._-]+/).filter(Boolean);
  if (first && second) {
    return (first.charAt(0) + second.charAt(0)).toUpperCase();
  }
  return local.slice(0, 2).toUpperCase();
}
