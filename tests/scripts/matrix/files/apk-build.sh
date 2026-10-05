#!/bin/sh
# Builds apk packages and repositories for the apk matrix. Sourced inside the
# tools container (apk-tools.Dockerfile), never run on its own. Packages are
# made the way abuild makes them: a data segment hashed with abuild-tar, a
# control segment with .PKGINFO carrying the data hash, the two concatenated.

# apk_build DIR NAME VERSION [DEPENDS]: writes DIR/NAME-VERSION.apk, an
# package that installs /usr/share/kurra-matrix/NAME holding "NAME@VERSION"
# (APK_TAG appended, to make other bytes of the same version). It is
# architecture-independent unless APK_ARCH names one; apk asks for a package
# under the directory of its own architecture.
apk_build() {
  local d="$1" name="$2" ver="$3" dep="${4:-}" t dh
  t="$(mktemp -d)"
  mkdir -p "$t/root/usr/share/kurra-matrix" "$d"
  printf '%s@%s%s\n' "$name" "$ver" "${APK_TAG:-}" >"$t/root/usr/share/kurra-matrix/$name"
  [ -z "${APK_BIGBYTES:-}" ] || head -c "$APK_BIGBYTES" /dev/urandom >"$t/root/usr/share/kurra-matrix/big"
  (cd "$t/root" && tar --format=posix --mtime=@1700000000 -cf - usr | abuild-tar --hash | gzip -n -9 >"$t/data.tar.gz")
  dh="$(sha256sum "$t/data.tar.gz" | cut -d' ' -f1)"
  {
    printf 'pkgname = %s\npkgver = %s\npkgdesc = kurra matrix package\n' "$name" "$ver"
    printf 'url = https://example.test\nbuilddate = 1700000000\npackager = matrix\n'
    printf 'size = 10\narch = %s\norigin = %s\nlicense = MIT\n' "${APK_ARCH:-noarch}" "$name"
    [ -z "$dep" ] || printf 'depend = %s\n' "$dep"
    printf 'datahash = %s\n' "$dh"
  } >"$t/.PKGINFO"
  (cd "$t" && tar --format=posix --mtime=@1700000000 -cf - .PKGINFO | abuild-tar --cut | gzip -n -9 >control.tar.gz)
  # With APK_SIGN=KEYDIR/LABEL the package carries a signature segment.
  [ -z "${APK_SIGN:-}" ] || (cd "$t" && abuild-sign -q -k "$APK_SIGN.rsa" -p "$APK_SIGN.rsa.pub" control.tar.gz)
  cat "$t/control.tar.gz" "$t/data.tar.gz" >"$d/$name-$ver.apk"
  rm -rf "$t"
}

# apk_keygen DIR LABEL: writes DIR/LABEL.rsa (private) and DIR/LABEL.rsa.pub,
# the key name clients know the key by being LABEL.rsa.pub.
apk_keygen() {
  mkdir -p "$1"
  openssl genrsa -out "$1/$2.rsa" 2048 2>/dev/null
  openssl rsa -in "$1/$2.rsa" -pubout -out "$1/$2.rsa.pub" 2>/dev/null
}

# apk_index DIR KEYDIR LABEL: writes DIR/APKINDEX.tar.gz for the packages in
# DIR, signed with abuild-sign.
apk_index() {
  (cd "$1" && apk index --allow-untrusted --no-warnings -o APKINDEX.tar.gz ./*.apk >/dev/null &&
    abuild-sign -k "$2/$3.rsa" -p "$2/$3.rsa.pub" APKINDEX.tar.gz >/dev/null 2>&1)
}
