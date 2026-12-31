# 0017: Variables with several values

Status: accepted (2026-12-31)

**Context.** Grafana replaces a multi-value variable by the text `{a,b}`. The API got this text as one value and found nothing. "All" of a site variable can select thousands of sites, but a query is limited to 50 (0007).

**Decision.**

- In list fields (site, priority, status, site type, metrics) each value of a variable becomes an entry. An entry is never split at commas, so a value cannot add entries.
- The text fields Device ID, Device IP, MAC Address and Issue Type accept several values separated by commas. At most 125 values per field, which is what a variable can deliver. The length limit per value (0007) stays.
- With more than 50 selected sites, the backend removes those below other selected sites. Issue queries find the same. Site health keeps the selected floors. Site health with the older API filters in the backend and does not need this step. Up to 10,000 IDs are accepted before this step, UUIDs only. If more than 50 remain, the query is an error.
- A typed `*` means what it meant in 1.5.0, alone and next to other values. Giving it the meaning "no filter" changed the rows of saved queries, and an alert rule stopped firing without an error.

| Field | `*` | `*` next to other values |
|---|---|---|
| Device ID, Device IP, MAC Address, Issue Type | sent; the specification describes it as a wildcard, so the issue must have a value | the text is sent as one value and not split |
| Site ID, issues | all issues | all issues |
| Site ID, site health | no site, with a notice if the table is empty | only the others count |
| Site name | error: not found | the same |
| Priority, status | left out | only the others count |
| Site type | error (1.5.0 sent it, and the API refused it) | the same |

- "All" of a variable whose custom "All" value is `*` removes the filter in the list fields, also next to other entries. The site names are removed together with the site IDs. The frontend recognizes it: Grafana inserts a custom "All" value without calling the format function, but calls it for every other value. The backend never learns of it, so `*` has one meaning there. This needs a field that is only the variable, such as `$site`, without a format.
- In the text fields, "All" with the value `*` sends `*`, as in 1.5.0.
- An unknown priority or status is left out, with a notice.
- The variable `sites` reads the site list: the text is the full path, the value the ID. `devices` and `macs` read the 125 newest issues of the dashboard time range, at least of the last 24 hours.

**Consequences.** "All" of a site variable that has no search text contains Global and means all sites, also issues without a site. "All" of `devices` or `macs` means the listed values, not all devices. With `*` as custom "All" value it means every issue that has a device or a MAC address.

`pkg/backend/testdata/star_1.5.0.json` holds the answers of 1.5.0 to queries with `*`. `TestFilters_StarOf150` compares them.
