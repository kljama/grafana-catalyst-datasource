# 0013: A site name that several sites have is an error

Status: accepted (2026-12-30), extended by 0016: site health has floors since 1.6.0

**Context.** Site names are unique only below the same parent. The plugin kept one ID per name, so a query for "HQ" silently used the last "HQ" of the site list. The site picker saves IDs and is not affected. Names without IDs come from variables and hand-written queries.

**Decision.** A name in a query is either the full path (`Global/Austria/Vienna/HQ`) or the plain name. Case does not matter. The full path is tried first. The full path of Global is `Global`.

- Issues query: a plain name that several sites have is an error. It gives the number of sites and asks for the full path or the ID. It does not list the paths, because they are text of Catalyst Center (0008).
- Incomplete site list (0007): a plain name is an error even if the list has it only once, because the missing part can have it again. A full path is accepted: names are unique below the same parent.
- Two sites can still have the same path if a name contains `/`. This is an error that asks for the ID.
- Site health query: it compares names with the result rows, so it shows all sites with the name, as before. A notice gives the number of sites with this name among the rows that are shown, not in the site list: other filters can hide some, and site health has no floors. A name that is in the site list but in no row is "no data", not an error.

Names are searched in the site list instead of an index. An index with all paths would need their memory a second time.

**Consequences.** Queries with an ambiguous name fail instead of showing the issues of one of the sites. On a system whose site list is cut, plain names do not work in issue queries.
