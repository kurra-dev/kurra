# Tools the apt matrix uses to make a repository and to sign a Release file:
# dpkg-deb builds packages, apt-ftparchive writes indexes and Release files,
# gpg makes and uses the signing keys. The clients under test are the plain
# debian images, which have none of these.
FROM debian:13-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends apt-utils gnupg xz-utils \
 && rm -rf /var/lib/apt/lists/*
