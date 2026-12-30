# 0001: The next release is 1.4.0

Status: accepted (2026-12-30)

**Context.** The last release is 1.0.5. The changelog already describes 1.1.0 to 1.3.0, which were never released. The planned 1.0.6 would sort below them, although it contains their features, and it breaks http setups (0003).

**Decision.** The next release is 1.4.0. `package.json` carries the version, so local builds no longer report 0.1.0. The changelog marks 1.1.0 to 1.3.0 as not released separately.

**Consequences.** The versions in `ACTION_PLAN.md` for later phases have to move. Panels saved with 1.4.0 do not work in 1.0.5.
