# 0016: Which rows a site health query shows

Status: accepted (2026-12-31)

**Context.** The plugin filtered site health by comparing IDs, parents and names with the rows. A site picked by ID also matched other sites with the same name. An area showed only the sites directly below it, and Global showed almost nothing. The older API adds the rows "All Sites" and "All Buildings", so sums counted everything twice.

**Decision.** Both APIs (0015) give the same rows:

- A selected site includes all sites below it, as in issue queries (0011). Global means all sites.
- If a query has site IDs, its names are only labels.
- A plain name that several sites have shows all of them, with a notice (0013).
- The total rows are left out. They are shown only if the query names them as the site.
- Site types are `area`, `building` and `floor`, in any case. Without a type: areas and buildings, as before, and floors that are selected themselves. Another type is an error, because the API ignores it without one.
- The filter for the parent site means the site directly above. It accepts a name, a path or an ID.

**Consequences.** Panels without a site filter have two rows less. Panels with an area have more rows. An area includes the devices of its buildings, so adding up areas and buildings still counts them more than once. While the site list is unavailable, the older API can only find the sites directly below a selected site; a notice says so.
