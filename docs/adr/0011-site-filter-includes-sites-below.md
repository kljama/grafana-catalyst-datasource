# 0011: A selected site includes the sites below it

Status: accepted (2026-12-30)

**Context.** The issues query sent `siteId`. The API compares it with the issue's own site, usually a floor or a building. A panel for an area was therefore empty although its floors had issues. `siteHierarchyId` holds the IDs from Global down to the site and accepts `*`.

The action plan (D3) wanted the prefix `<siteHierarchyId of the site>*`. The 3.1.6 specification describes the value as `a/b/c`, but its examples show `/a/b/c/`. If the site list and the issues differ in the first slash, a prefix matches nothing, and the API reports no error.

**Decision.** For each selected site the plugin sends `siteHierarchyId=*<site ID>*`. This works with both spellings.

| Selection | Filter |
|---|---|
| Site in the site list, or any UUID | `*<ID>*` |
| Global, also together with other sites | none: all issues, also those without a site |
| `*` (usual "All" value of a variable) | none |
| Anything else, for example `$site` of a missing variable | the text without `*` around it, so that a short text does not match many sites |
| A text that contains `*` itself, for example `**` | error: it would select more sites than the query shows |

Selected sites that are not in a complete site list cause a notice on the panel. The site list only adds to the filter: a query waits at most 5 seconds for it and works without it. If an expired list is in the cache, the wait is much shorter (0007).

**Consequences.** Panels with an area or a building show more issues than before. A query with a site filter needs the site list, which is one more request in 5 minutes. While the site list is unavailable, Global is filtered like any other site, so issues without a site are missing.

**Not verified.** The sandbox accepts these filters, also 50 of them, but it has no issues. What a real 3.1.6 system returns for an area, a building and a floor still has to be checked.
