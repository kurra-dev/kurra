#!/usr/bin/env bash
# Builds small noarch packages with rpmbuild for the RPM matrix. Sourced inside
# a fedora container that has rpm-build installed; never run on the host.
#
#   build OUTDIR NAME VERSION RELEASE
#
# Environment, read per call: EPOCH, FORMAT (4 or 6, default 4), REQUIRES,
# PROVIDES, OBSOLETES, CONFLICTS and SUGGESTS (comma-separated capabilities),
# TAG (appended to the marker file), BIGBYTES (an incompressible file of that
# size), BINFILE (a file installed under /usr/bin, to make a file dependency).
# The package installs /usr/share/kurra-matrix/NAME holding
# "NAME@VERSION-RELEASETAG".
build() {
  local out="$1" name="$2" version="$3" release="$4"
  local top
  top="$(mktemp -d)"
  mkdir -p "$top"/{SPECS,BUILD,RPMS,SOURCES,SRPMS,BUILDROOT}
  {
    printf 'Name: %s\nVersion: %s\nRelease: %s\n' "$name" "$version" "$release"
    [ -z "${EPOCH:-}" ] || printf 'Epoch: %s\n' "$EPOCH"
    printf 'Summary: matrix package %s\nLicense: MIT\nBuildArch: noarch\n' "$name"
    [ -z "${REQUIRES:-}" ] || printf 'Requires: %s\n' "${REQUIRES//,/, }"
    [ -z "${PROVIDES:-}" ] || printf 'Provides: %s\n' "${PROVIDES//,/, }"
    [ -z "${OBSOLETES:-}" ] || printf 'Obsoletes: %s\n' "${OBSOLETES//,/, }"
    [ -z "${CONFLICTS:-}" ] || printf 'Conflicts: %s\n' "${CONFLICTS//,/, }"
    [ -z "${SUGGESTS:-}" ] || printf 'Suggests: %s\n' "${SUGGESTS//,/, }"
    printf '\n%%description\nMatrix package.\n\n%%install\n'
    printf 'mkdir -p %%{buildroot}/usr/share/kurra-matrix\n'
    printf 'printf "%%s" "%s@%s-%s%s" > %%{buildroot}/usr/share/kurra-matrix/%s\n' \
      "$name" "$version" "$release" "${TAG:-}" "$name"
    if [ -n "${BINFILE:-}" ]; then
      printf 'mkdir -p %%{buildroot}/usr/bin\nprintf "#!/bin/sh\\n" > %%{buildroot}%s\nchmod 755 %%{buildroot}%s\n' "$BINFILE" "$BINFILE"
    fi
    if [ -n "${BIGBYTES:-}" ]; then
      printf 'head -c %s /dev/urandom > %%{buildroot}/usr/share/kurra-matrix/%s.bin\n' "$BIGBYTES" "$name"
    fi
    printf '\n%%files\n/usr/share/kurra-matrix/%s\n' "$name"
    [ -z "${BINFILE:-}" ] || printf '%s\n' "$BINFILE"
    [ -z "${BIGBYTES:-}" ] || printf '/usr/share/kurra-matrix/%s.bin\n' "$name"
  } >"$top/SPECS/p.spec"
  rpmbuild -bb --quiet --define "_topdir $top" --define "_rpmformat ${FORMAT:-4}" \
    --define '_buildhost matrix' --define 'source_date_epoch_from_changelog 0' "$top/SPECS/p.spec" >/dev/null 2>"$top/err" || { cat "$top/err" >&2; return 1; }
  mkdir -p "$out"
  cp "$top"/RPMS/noarch/*.rpm "$out/"
  rm -rf "$top"
}
