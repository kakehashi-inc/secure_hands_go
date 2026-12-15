# Security Policy

SecureHands is a file exchange server, so security reports have the highest
priority. Thank you for helping keep its users safe.

## Supported versions

Only the latest release is supported. Fixes are published as a new release;
older releases do not receive patches.

## Reporting a vulnerability

Report vulnerabilities only through GitHub private vulnerability reporting:
open the **Security** tab of this repository and choose
**Report a vulnerability**.

- Do not open a public issue, pull request or discussion about a
  vulnerability.
- There is no e-mail address for security reports.

Please include:

- the affected version or versions;
- the steps to reproduce the problem;
- the impact you expect (what an attacker can read, change or prevent);
- when you plan to make the problem public, if you do.

## Response targets

Days are business days, counted from the day the report arrives.

| Step | Target |
| --- | --- |
| Confirmation that the report was received | within 5 days |
| Result of the assessment | within 10 days |
| Fix released, severity Critical or High | within 30 days |
| Fix released, severity Medium or Low | within 90 days |

Severity is rated with CVSS v4.0.

## Disclosure

After a fix is released, the vulnerability is published as a GitHub Security
Advisory and in the Security section of the changelog. Reporters are credited
by name if they wish.

## Out of scope

- Attacks that assume control of the host or of the data directory.
- Configurations that the operating documentation advises against, including
  serving the site over plain HTTP.
- Cross-site scripting that affects only the person who enters the script.
- Denial of service by sheer volume of traffic.
- Versions that are not supported (see above).

## Detecting leaked API keys

API keys have a fixed format so that secret scanners can find them in
repositories, logs and pastes:

```text
shk_[0-9A-Za-z]{46}
```
