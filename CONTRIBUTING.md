# Contributing to Flowalyzer

Thanks for your interest in contributing. Flowalyzer is in early development,
so this guide will grow as the codebase does.

Everyone participating in the project is expected to follow the
[Code of Conduct](CODE_OF_CONDUCT.md).

## License

Flowalyzer is licensed under the [Apache License 2.0](LICENSE). By
contributing, you agree that your contributions are licensed under the same
terms.

## Developer Certificate of Origin (DCO)

Every commit must be signed off to certify that you wrote the change, or
otherwise have the right to submit it, under the project's license. The full
text is at <https://developercertificate.org/>.

Sign off by adding `-s` when you commit:

```sh
git commit -s -m "Describe your change"
```

This adds a line like the following to the commit message:

```
Signed-off-by: Your Name <you@example.com>
```

Pull requests with unsigned commits can't be merged. To sign off commits you
already made, run `git rebase --signoff master` and force-push your branch.

## Original work only

Flowalyzer must remain freely licensable under Apache-2.0. Please:

- **Write your own code.** Don't copy code, configuration formats,
  documentation, or other assets from projects under licenses that are
  incompatible with Apache-2.0, such as the GPL or AGPL.
- **Don't base contributions on such projects' source code.** In particular,
  don't base them on the source of other flow analyzers. Ideas, public
  protocol specifications (for example RFC 7011 for IPFIX), and vendor
  documentation are fine.
- **Check new dependencies.** They must use a license compatible with
  Apache-2.0, such as MIT, BSD, ISC, or Apache-2.0. CI checks this.

## Dependencies

We use the latest stable release of every language, framework, and library.
When you add a dependency, use its current stable version. Don't add
libraries that are unmaintained or deprecated.

## Development setup

Instructions will be added as the project scaffold lands.
