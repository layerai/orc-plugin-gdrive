# Contributing to the ORC plugin for Google Drive

This repository follows the [ORC contributing guide](https://github.com/layerai/orc/blob/main/CONTRIBUTING.md):
the same Code of Conduct, pull request process and [DCO](https://developercertificate.org/) sign-off
(`git commit -s`). What is specific here:

- The plugin is a thin client of the Drive API v3. orc uploads the files; the plugin only makes
  folders, starts uploads and moves what it replaces to the trash.
- Never commit access tokens or test accounts. The end-to-end tests run against a local fake of
  Drive.
- Problems with Google Drive itself go to Google; problems with this plugin go to this
  repository's issues.

## License

By contributing, you agree that your contributions are licensed under the [Apache License 2.0](LICENSE).
