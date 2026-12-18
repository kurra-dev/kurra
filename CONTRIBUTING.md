# Contributing to Kurra

Thanks for your interest in Kurra. Bug reports, feature requests and
questions are welcome as [issues](https://github.com/kurra-dev/kurra/issues).
To report a security problem, follow [SECURITY.md](SECURITY.md) instead of
opening an issue.

## Pull requests and the Contributor License Agreement

We're setting up signing for our Contributor License Agreement (CLA). Until
it is live we can't merge pull requests from outside contributors. You're
welcome to open one, and it will wait for the CLA.

Kurra is developed by Kurra Tech Limited. The server is open source under
the [AGPL-3.0](LICENSE), and Kurra Tech Limited also sells a commercial
edition built on the same code. The CLA is what lets your contribution go
into both. In plain terms:

- **You keep the copyright** in your contribution.
- **You confirm it's yours to give**: it's your original work, and if your
  employer has rights in it, they've agreed. Code from someone else has to
  be submitted separately and marked with where it came from.
- **You give Kurra Tech Limited a broad, non-exclusive licence** to use,
  change and distribute it under any licence, including in the commercial
  edition, which is not open source.
- **You give a patent licence** for any of your patents that your
  contribution uses, so you can't later bring a patent claim over the code
  you contributed.
- The agreement is governed by the law of England and Wales.

The full text is what counts:

- [Individual CLA](contributing/CLA.md), for contributions you make yourself
- [Entity CLA](contributing/CLA-entity.md), for contributions owned by your
  employer or another organisation

To sign as an individual: when you open a pull request, the CLA Assistant
bot comments with a link, and you sign with your GitHub account. You only
sign once. If your employer owns your work, someone who can sign for them
accepts the entity CLA through the same link, then emails
[legal@kurra.dev](mailto:legal@kurra.dev) with the GitHub accounts it covers.

## Making a change

- `make help` lists every target. `make ci` runs formatting, vet, lint and
  the tests that need no services; the [README](README.md#developing) covers
  the dev stack.
- The REST API conventions are in [contributing/api.md](contributing/api.md),
  and the product's wording follows
  [contributing/glossary.md](contributing/glossary.md).
- Keep pull requests focused, say what changed and why, and list the
  commands you ran to check it. The pull request template has the
  checklist.
