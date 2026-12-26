# Security Policy

## Reporting a vulnerability

Please report security issues privately by email to
**Mohamedabdullahsalahi@gmail.com**. Please do not open a public issue for a
suspected vulnerability.

Include, where possible:

- the Lithos version (`lithosd -version` or `lithos version`) and how you
  built it;
- a minimal reproduction (commands, input documents, and expected vs. actual
  behaviour);
- the impact you observed.

## Scope and posture

Lithos is a single-node document database for study and local use. As stated
in the README, there is **no authentication and no TLS**: the server speaks
plaintext OP_MSG over TCP and trusts every client. Never expose it to an
untrusted network.

Reports about missing authentication or TLS on their own are therefore
expected behaviour, not vulnerabilities. Reports that show a way to escape
that intended boundary - for example data corruption or disclosure caused by
malformed input from a client that can already connect - are in scope.

## Supported versions

Only the latest release line is expected to receive fixes. Please reproduce
against a current build from `main` before reporting.
