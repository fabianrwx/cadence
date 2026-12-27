# Security Policy

Cadence executes autonomous coding agents, manages encrypted Git/LLM credentials, and runs automated Git integrations — we treat security vulnerabilities with the highest priority.

---

## Reporting a Vulnerability

**Please do NOT open a public GitHub issue for security vulnerabilities.**

Instead, please report suspected vulnerabilities privately using **GitHub Private Vulnerability Reporting**:

1. Go to the **Security** tab of `fabianrwx/cadence`.
2. Click **Advisories → Report a vulnerability**.
3. Include:
   - Affected component(s) and version/commit SHA
   - Step-by-step reproduction instructions or proof of concept
   - Expected impact and any suggested remediation

We aim to acknowledge reports within **48 hours** and coordinate disclosure once a fix is verified and released.

---

## Security Architecture & Threat Model

Cadence maintains an executable threat model in [SECURITY_THREAT_MODEL.md](SECURITY_THREAT_MODEL.md) mapping invariants (**T1–T13**) 1:1 to automated `-race` tests in `internal/security/adversarial_test.go` and package test suites, covering:

- Multi-user session security (Argon2id, `HttpOnly`/`SameSite`/`Secure` cookies, per-IP rate limiting, same-origin CSRF checks, strict CSP)
- First-run one-time admin setup token & single-use team invite links
- Versioned AES-256-GCM encryption at rest (`CADENCE_CREDENTIAL_KEY`, `self-test`, atomic `rotate-key`)
- Least-privilege per-provider LLM API key scoping & scrubbed subprocess environments
- Capability-scoped, host-pinned, loopback-only Git credential broker
- Fail-closed HTTPS host allowlisting & SSRF/redirect guards for outbound webhooks
- Hardcoded allowlists for managed agent CLI & `mise` toolchain installs
