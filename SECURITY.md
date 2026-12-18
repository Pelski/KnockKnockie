# Security policy

KnockKnockie is a gate in front of other software, so a flaw in it can expose everything behind it. Reports are welcome and taken
seriously.

## Reporting a vulnerability

**Do not open a public issue.** Use GitHub's private vulnerability reporting: on the repository's *Security* tab choose *Report
a vulnerability* (https://github.com/Pelski/knockknockie/security/advisories/new). If unavailable, write to
pelski@togi.media to arrange a private channel before sending details.

Include what you can: the version (`knockknockie version`), the proxy and its configuration (with secrets removed), what you did,
what you expected and what happened, and, if you have one, a proof of concept. Do not include real tokens, keys or addresses of
systems that are not yours.

## What to expect

- An acknowledgement within a few days. This is a volunteer project; there is no service-level agreement.
- A discussion of severity and a fix developed in private, then a release and a published advisory crediting you, unless you prefer
  not to be named.
- Please give us a reasonable time to ship a fix before you disclose publicly; we will say how long we need.

## Scope

In scope: the server (`server/`), the Knockie apps (`ios/`, `android/`), the container image and the examples in `deploy/`: bypassing
the gate, forging or replaying approvals, reading or changing state without authorisation, key or token disclosure, injection into
the pages, denial of service that exploits an unbounded resource, insecure defaults in the examples.

Out of scope: a problem that needs control of the proxy, the server or an approved phone (the
[security model](docs/security.md) says what is trusted), missing hardening that the documentation already lists as your job,
vulnerabilities in the software behind the gate, in Caddy, Traefik, nginx, Docker or the operating systems, social engineering of the
owner, and reports from automated scanners without an exploitable issue.

## Supported versions

KnockKnockie is in early access. Report issues against the latest release or `main` and include the exact tag or commit.
There are no maintained backport branches.

## Hardening

[docs/security.md](docs/security.md) has the threat model and a checklist for running it safely.
