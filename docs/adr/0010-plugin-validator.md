# 0010: What the plugin validator has to accept

Status: accepted (2026-12-30), completed by 0021

**Context.** Grafana's plugin validator can check the built zip alone, or the zip together with the source. For the zip it reports only "unsigned". With the source it also reports the own Magefile, a missing Go build manifest, and known vulnerabilities in build and test tools (`parse5` through jsdom, `serialize-javascript` through webpack plugins).

**Decision.**

- A release is gated on the built zip, because that is what users install. The only accepted finding is "unsigned plugin".
- `package.json` lifts `parse5` and `serialize-javascript` to fixed versions with npm `overrides`. The packages that need them do not allow these versions yet. Remove an override as soon as its parent package does, and at once if it breaks a check.
- The build targets of the plugin SDK and the Go build manifest follow in milestone M4.

**Consequences.** The check with source stays red until M4. `parse5` 8 is an ES module, so the unit tests need Node 22.12 or later. Neither package is part of `module.js`.
