#!/usr/bin/env bash
# Builds small binary packages with dpkg-deb for the apt matrix and writes the
# upstream repositories its mirrors serve. Sourced inside the apt-tools image
# (dpkg-deb, apt-ftparchive and gpg installed); never run on the host.
#
#   build OUTDIR NAME VERSION [ARCH]
#
# Environment, read per call: DEPENDS and PROVIDES (comma-separated), TAG
# (appended to the marker file), BIGBYTES (an incompressible file of that
# size). The package installs /usr/share/kurra-matrix/NAME holding
# "NAME@VERSIONTAG".
export SOURCE_DATE_EPOCH=1700000000

build() {
  local out="$1" name="$2" version="$3" arch="${4:-all}"
  local top
  top="$(mktemp -d)"
  mkdir -p "$top/DEBIAN" "$top/usr/share/kurra-matrix"
  {
    printf 'Package: %s\nVersion: %s\nArchitecture: %s\n' "$name" "$version" "$arch"
    printf 'Maintainer: matrix <matrix@kurra.test>\nSection: misc\nPriority: optional\n'
    [ -z "${DEPENDS:-}" ] || printf 'Depends: %s\n' "${DEPENDS//,/, }"
    [ -z "${PROVIDES:-}" ] || printf 'Provides: %s\n' "${PROVIDES//,/, }"
    printf 'Description: matrix package %s\n Installs a marker file.\n' "$name"
  } >"$top/DEBIAN/control"
  printf '%s@%s%s' "$name" "$version" "${TAG:-}" >"$top/usr/share/kurra-matrix/$name"
  [ -z "${BIGBYTES:-}" ] || head -c "$BIGBYTES" /dev/urandom >"$top/usr/share/kurra-matrix/$name.bin"
  mkdir -p "$out"
  dpkg-deb --root-owner-group -Zxz --build "$top" "$out/${name}_${version}_${arch}.deb" >/dev/null
  rm -rf "$top"
}

# sign_release DIR KEY: DIR/Release becomes DIR/InRelease and DIR/Release.gpg,
# signed by KEY (a user id in the current GNUPGHOME).
sign_release() {
  gpg --batch --yes -u "$2" --digest-algo SHA512 --clearsign -o "$1/InRelease" "$1/Release"
  gpg --batch --yes -u "$2" --digest-algo SHA512 --armor --detach-sign -o "$1/Release.gpg" "$1/Release"
}

# write_release DIR SUITE [ARCHITECTURES]: DIR/Release for the indexes below
# DIR, with by-hash copies of every index file.
write_release() {
  local dir="$1" suite="$2" archs="${3:-amd64}"
  apt-ftparchive \
    -o "APT::FTPArchive::Release::Origin=matrixup" -o "APT::FTPArchive::Release::Label=matrixup" \
    -o "APT::FTPArchive::Release::Suite=${suite}" -o "APT::FTPArchive::Release::Codename=${suite}" \
    -o "APT::FTPArchive::Release::Architectures=${archs}" -o "APT::FTPArchive::Release::Components=main" \
    -o "APT::FTPArchive::Release::Acquire-By-Hash=yes" \
    release "$dir" >"$dir/Release.new"
  mv "$dir/Release.new" "$dir/Release"
}

# by_hash DIR: copies each Packages file in DIR into DIR/by-hash/SHA256/<hash>
# and DIR/by-hash/SHA512/<hash>.
by_hash() {
  local f h
  mkdir -p "$1/by-hash/SHA256" "$1/by-hash/SHA512"
  for f in "$1"/Packages "$1"/Packages.gz "$1"/Packages.xz; do
    h="$(sha256sum "$f" | cut -d' ' -f1)"
    cp "$f" "$1/by-hash/SHA256/$h"
    h="$(sha512sum "$f" | cut -d' ' -f1)"
    cp "$f" "$1/by-hash/SHA512/$h"
  done
}

# index_pool ROOT PATH OUT: Packages, Packages.gz and Packages.xz in OUT for
# the package files under ROOT/PATH, with Filename relative to ROOT.
index_pool() {
  local root="$1" path="$2" out="$3"
  mkdir -p "$out"
  (cd "$root" && apt-ftparchive packages "$path") >"$out/Packages"
  gzip -9nk "$out/Packages"
  xz -9ek "$out/Packages"
}
