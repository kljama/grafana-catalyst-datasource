# 0012: Columns of the issues table

Status: accepted (2026-12-30)

**Context.** The columns Device ID, MAC and Rule read fields that the issues API does not have, so they were always empty. Title showed the internal key, for example `switch_cpu_high`.

**Decision.** The columns follow the 3.1.6 specification (D6 in the action plan).

| Column | Source |
|---|---|
| Title | `summary`, otherwise `name` |
| Device ID | `entityId` if `entityType` is `network device` or `sensor` |
| MAC | `entityId` if `entityType` is `client`, or if it is the MAC address of a network device |
| Issue Type (new) | `name` |
| Entity Type (new) | `entityType` |
| Last Occurred (new) | `mostRecentOccurredTime`; empty if missing |

Rule is removed. The new columns are at the end, and all other names and their order stay.

An access point can be identified by its MAC address instead of a UUID. The value then appears in both columns: Device ID always names the device, and only the MAC filter of the query accepts the value.

An issue of type `application` has no ID column. Its title names the application.

**Consequences.** Panels that look for the internal key in Title have to use Issue Type. Panels that refer to Rule lose an empty column. "Time" is still the first occurrence, although issues are sorted by the last one.

**Not verified.** No real issue was available. The types and IDs come from the specification and its example, which has a switch only.
