# Security policy

## Reporting a vulnerability

Please report security problems privately through GitHub: on the repository's **Security** tab,
choose **Report a vulnerability**. Don't open a public issue for them.

Include what you found, how to reproduce it, and the version (`ModelGrimoire.exe -version`). If
you aren't sure it is a security problem, or have only part of it, report it anyway. You'll get
an answer within a week. Fixes ship in a new release, and the advisory credits you unless you'd
rather it didn't.

## Supported versions

Only the latest release gets security fixes. On Windows, self-update (on by default)
keeps the app current; on Linux, a new release is unpacked over the old one.

## How the app protects itself

The threat model and every control are in [docs/security.md](docs/security.md).
