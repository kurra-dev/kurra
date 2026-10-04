# Tools the apk matrix uses to make packages and repositories and to sign an
# index: abuild-tar and abuild-sign build and sign them, openssl makes the
# keys and the signature of the pending index. The clients under test are the
# plain alpine images, which have none of these.
FROM alpine:3.20
RUN apk add --no-cache abuild openssl tar
