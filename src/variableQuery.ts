// variableQuery.ts: the two saved forms of a template variable query.
// The variable editor saves an object ({ type: 'sites', search: 'x' }). Provisioned
// dashboards and Grafana's own text field can also hold text: sites(search:"x").
import type { CatalystVariableQuery } from './types';

type QType = CatalystVariableQuery['type'];

const TYPES: QType[] = ['priorities', 'issueStatuses', 'sites', 'devices', 'macs'];

/** Builds the query object. Types without a search ignore it. */
export function buildVariableQuery(type: QType, search?: string): CatalystVariableQuery {
  if (type === 'priorities' || type === 'issueStatuses') {
    return { type };
  }
  return { type, search: (search ?? '').trim() || undefined };
}

/** Text form of a query, shown in the editor and in Grafana's variable list. */
export function definitionFor(q: CatalystVariableQuery): string {
  return 'search' in q && q.search ? `${q.type}(search:"${q.search}")` : `${q.type}()`;
}

/** Reads the object or the text form. Returns undefined for anything else. */
export function parseVariableQuery(raw: unknown): CatalystVariableQuery | undefined {
  let name: unknown;
  let search: unknown;
  if (typeof raw === 'string') {
    const match = /^\s*(\w+)\s*(?:\(\s*(?:search\s*:\s*"(.*)"\s*)?\)\s*)?$/.exec(raw);
    name = match?.[1];
    search = match?.[2];
  } else if (raw && typeof raw === 'object') {
    ({ type: name, search } = raw as { type?: unknown; search?: unknown });
  }
  const type = TYPES.find((t) => typeof name === 'string' && t.toLowerCase() === name.toLowerCase());
  return type && buildVariableQuery(type, typeof search === 'string' ? search : undefined);
}
