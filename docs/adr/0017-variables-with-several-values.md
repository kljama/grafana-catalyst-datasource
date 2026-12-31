# 0017: Variables with several values

Status: accepted (2026-12-31)

**Context.** Grafana replaces a multi-value variable by the text `{a,b}`. The API got this text as one value and found nothing. "All" of a site variable can select thousands of sites, but a query is limited to 50 (0007).

**Decision.**

- In list fields (site, priority, status, site type, metrics) each value of a variable becomes an entry. An entry is never split at commas, so a value cannot add entries.
- The text fields Device ID, Device IP, MAC Address and Issue Type accept several values separated by commas. At most 125 values per field, which is what a variable can deliver. The length limit per value (0007) stays.
- With more than 50 selected sites, the backend removes those below other selected sites. Issue queries find the same. Site health keeps the selected floors. Site health with the older API filters in the backend and does not need this step. Up to 10,000 IDs are accepted before this step, UUIDs only. If more than 50 remain, the query is an error.
- `*` as a value removes the filter, also next to other values (`x,*`).
- An unknown priority or status is left out, with a notice.
- The variable `sites` reads the site list: the text is the full path, the value the ID. `devices` and `macs` read the 125 newest issues of the dashboard time range, at least of the last 24 hours.

**Consequences.** "All" of a site variable that has no search text contains Global and means all sites, also issues without a site. "All" of `devices` or `macs` means the listed values, not all devices. Use a custom "All" value `*` for that.
