# 0013: A site name that several sites have is an error

Status: accepted (2026-12-30)

**Context.** Site names are unique only below the same parent. The plugin kept one ID per name, so a query for "HQ" silently used the last "HQ" of the site list. The site picker saves IDs and is not affected. Names without IDs come from variables and hand-written queries.

**Decision.** A name in a query is either the full path (`Global/Austria/Vienna/HQ`) or the plain name. Case does not matter. The full path is tried first.

- Issues query: a plain name that several sites have is an error. It gives the number of sites and asks for the full path or the ID. It does not list the paths, because they are text of Catalyst Center (0008).
- Site health query: it compares names with the result rows, so it shows all sites with the name, as before, and now says so in a notice.

Names are searched in the site list instead of an index. An index with all paths would need their memory a second time.

**Consequences.** Queries with an ambiguous name fail instead of showing the issues of one of the sites.
