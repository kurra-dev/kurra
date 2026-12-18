# Security policy

## Reporting a vulnerability

Please report security problems privately through GitHub:
[report a vulnerability](https://github.com/kurra-dev/kurra/security/advisories/new).
Don't open a public issue, pull request or discussion for a security problem.

Include what you can of:

- the affected version or commit, and the edition (open source or enterprise)
- the steps or a proof of concept that shows the problem
- what an attacker gains, for example access to another tenant's data or
  the ability to serve a tampered artifact

We'll confirm we've received the report, keep you updated while we work on
it, and agree a disclosure date with you. Once a fix is released we publish
a GitHub security advisory and credit you, unless you'd rather not be named.

## Scope

This policy covers the Kurra server, its web console, the Helm chart and the
container images built from this repository. Problems in Kurra's commercial
edition can be reported the same way.

## Supported versions

Kurra is pre-1.0. Fixes go into `main` and the next release; older releases
are not patched.
