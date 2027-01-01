# Security policy

`ghost-images` is pre-1.0; only the latest release receives security fixes.

## Reporting a vulnerability

Report privately through GitHub Security Advisories on this repository. Please do not open a
public issue for a vulnerability. Include a description, reproduction steps, the affected
version or commit, and your view of the severity.

## In scope

- Leaking a Ghost Admin API key or model API key through logs, errors or stored files
- A write to a Ghost post that the user did not approve with `apply`
- Code execution or path traversal in the CLI
- Weaknesses in the build and release pipeline
