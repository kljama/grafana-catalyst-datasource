// This file implements the main frontend logic for the Catalyst datasource plugin.
// It extends DataSourceWithBackend, which means most query logic is handled by the Go backend.
// This class is responsible for:
// - Providing default query values for new panels
// - Filtering out invalid queries before sending to the backend
// - Implementing template variable queries (metricFindQuery)

import { DataSourceWithBackend, getTemplateSrv } from '@grafana/runtime';
import type {
  CoreApp,
  DataSourceInstanceSettings,
  MetricFindValue,
  ScopedVars,
  TimeRange,
} from '@grafana/data';
import {
  DEFAULT_QUERY as DEFAULTS,
  type CatalystQuery,
  type CatalystJsonData,
  type CatalystSite,
  type CatalystVariableQuery,
} from './types';
import { parseError } from './errors';
import { migrateQuery } from './migrations';
import { interpolateList, selectsAll, splitText } from './interpolation';
import { DEFAULT_HEALTH_METRICS } from './healthMetrics';
import { parseVariableQuery } from './variableQuery';
import { logger } from './logger';

type InstanceSettings = DataSourceInstanceSettings<CatalystJsonData>;

// PAGE_SIZE: Number of rows to fetch per page when populating template variables.
// The assuranceIssues API accepts at most 25 per request, and its offset starts at 1.
// MAX_PAGES: Maximum number of pages to fetch (prevents excessive API calls).
const PAGE_SIZE = 25;
const MAX_PAGES = 5; // variable helper only

const DAY = 24 * 60 * 60 * 1000;
const MAX_ISSUE_RANGE = 180 * DAY; // limit of the issues API

const MAC = /^([0-9a-f]{2}:){5}[0-9a-f]{2}$/i;

/** The device of an issue, for the filter Device ID. It needs a UUID. */
function issueDevice(entityType: string, entityId: string): boolean {
  return entityType === 'network device' && !MAC.test(entityId);
}

/** The client of an issue, or a device that Catalyst Center identifies by its MAC address. */
function issueMac(entityType: string, entityId: string): boolean {
  return entityType === 'client' || (entityType === 'network device' && MAC.test(entityId));
}

export class DataSource extends DataSourceWithBackend<CatalystQuery, CatalystJsonData> {
  instanceSettings: InstanceSettings;
  private log = logger.child('DataSource');

  constructor(instanceSettings: InstanceSettings) {
    super(instanceSettings);
    this.instanceSettings = instanceSettings;
    this.log.debug('DataSource initialized', { uid: instanceSettings.uid });
  }

  // Returns the default query structure for new panels/targets.
  getDefaultQuery(app: CoreApp): Partial<CatalystQuery> {
    // Use endpoint from config if available
    const endpoint = (this.instanceSettings.jsonData?.endpoint ?? 'alerts') as CatalystQuery['endpoint'];
    return endpoint === 'siteHealth'
      ? { ...DEFAULTS, endpoint, queryType: 'siteHealth', metrics: DEFAULT_HEALTH_METRICS }
      : { ...DEFAULTS, endpoint, queryType: 'alerts' };
  }

  // filterQuery is called by Grafana to prevent the execution of empty or invalid queries.
  // We allow all queries to pass through, as the backend handles validation.
  filterQuery(query: CatalystQuery): boolean {
    return true;
  }

  // applyTemplateVariables is a required method that Grafana uses to substitute
  // template variables into a query before sending it to the backend. It also runs
  // for Explore links (interpolateVariablesInQueries).
  //
  // Missing fields must stay undefined: templateSrv.replace(undefined) returns '',
  // and the backend expects lists for siteId/siteName.
  applyTemplateVariables(query: CatalystQuery, scopedVars: ScopedVars): CatalystQuery {
    const q = migrateQuery(query);
    const replaceString = (val: string | undefined) =>
      val === undefined ? undefined : getTemplateSrv().replace(val, scopedVars);
    // "All" with the value * removes the filter. A typed * stays, with its meaning of 1.5.0
    // (ADR-0017).
    const replaceList = (val: string[] | undefined) =>
      val === undefined ? undefined : selectsAll(val, scopedVars) ? [] : interpolateList(val, scopedVars);
    // One text for several values. The backend splits it at the commas, but not next to a *.
    const replaceText = (val: string | undefined) =>
      val === undefined || splitText(val).includes('*')
        ? replaceString(val)
        : interpolateList(splitText(val), scopedVars).join(',');

    return {
      ...q,
      siteId: replaceList(q.siteId),
      // With IDs, these are the labels of the picker. The older site health API also shows
      // sites with these names, as in 1.5.0 (ADR-0018). The new picker saves full paths,
      // which match no other site.
      siteName: selectsAll(q.siteId ?? [], scopedVars) ? [] : replaceList(q.siteName),
      priority: replaceList(q.priority),
      status: replaceList(q.status),
      siteType: replaceList(q.siteType),
      metrics: replaceList(q.metrics),
      networkDeviceId: replaceText(q.networkDeviceId),
      networkDeviceIpAddress: replaceText(q.networkDeviceIpAddress),
      macAddress: replaceText(q.macAddress),
      issueName: replaceText(q.issueName),
      parentSiteName: replaceString(q.parentSiteName),
      parentSiteId: replaceString(q.parentSiteId),
    };
  }

  /**
   * Implements template variable support for the plugin.
   * Supports the following variable types:
   * - priorities: Returns static list P1..P4
   * - issueStatuses: Returns static list ACTIVE/IGNORED/RESOLVED
   * - sites: all sites; the text is the full path, the value the ID
   * - devices, macs: devices and clients of the newest issues
   * The query is the object saved by the variable editor or its text form, e.g. priorities().
   */
  async metricFindQuery(
    raw?: CatalystVariableQuery | string,
    options?: { range?: TimeRange; scopedVars?: ScopedVars }
  ): Promise<MetricFindValue[]> {
    const q = raw ? parseVariableQuery(raw) : ({ type: 'priorities' } as const);
    const search = q && 'search' in q ? getTemplateSrv().replace(q.search, options?.scopedVars) : undefined;

    switch (q?.type) {
      case 'priorities':
        return ['P1', 'P2', 'P3', 'P4'].map((v) => ({ text: v, value: v }));

      case 'issueStatuses':
        return ['ACTIVE', 'IGNORED', 'RESOLVED'].map((v) => ({ text: v, value: v }));

      case 'sites':
        return this.siteValues(search);

      case 'devices':
        return this.uniqueFromIssues(issueDevice, search, options?.range);

      case 'macs':
        return this.uniqueFromIssues(issueMac, search, options?.range);

      default:
        return [];
    }
  }

  private async siteValues(search?: string): Promise<MetricFindValue[]> {
    let sites: CatalystSite[];
    try {
      sites = await this.getResource<CatalystSite[]>('sites');
    } catch (error) {
      throw parseError(error);
    }
    const s = (search ?? '').toLowerCase().trim();
    return sites
      .map((site) => ({ text: site.nameHierarchy || site.name, value: site.id }))
      .filter(({ text, value }) => !s || text.toLowerCase().includes(s) || value.toLowerCase() === s)
      .sort((a, b) => a.text.localeCompare(b.text));
  }

  /**
   * Returns the different entity IDs of recent issues that match isWanted, for template
   * variables.
   * - Issues of the variable's time range, but at least of the last 24 hours
   * - The newest MAX_PAGES * PAGE_SIZE issues, to avoid excessive API calls
   * - Applies the optional search text to the values
   */
  private async uniqueFromIssues(
    isWanted: (entityType: string, entityId: string) => boolean,
    search?: string,
    range?: TimeRange
  ): Promise<MetricFindValue[]> {
    const out = new Set<string>();
    const end = range?.to.valueOf() ?? Date.now();
    const start = Math.max(Math.min(range?.from.valueOf() ?? end, end - DAY), end - MAX_ISSUE_RANGE);
    const s = (search ?? '').toLowerCase().trim();

    let offset = 1;
    for (let page = 0; page < MAX_PAGES; page++) {
      const params = new URLSearchParams({
        startTime: String(start),
        endTime: String(end),
        limit: String(PAGE_SIZE),
        offset: String(offset),
      });

      try {
        // getResource calls the backend's CallResource handler, which proxies to the Catalyst Center API.
        const data: any = await this.getResource<any>(`issues?${params.toString()}`);
        const arr: any[] = Array.isArray(data) ? data : data?.response ?? [];
        if (!arr.length) {
          break;
        }

        this.log.debug('Fetched issues for variable', { page, count: arr.length });

        for (const it of arr) {
          const id = typeof it?.entityId === 'string' ? it.entityId.trim() : '';
          const type = String(it?.entityType ?? '').toLowerCase();
          if (id && isWanted(type, id) && (!s || id.toLowerCase().includes(s))) {
            out.add(id);
          }
        }

        if (arr.length < PAGE_SIZE) {
          break;
        }
        offset += PAGE_SIZE;
      } catch (error) {
        // Parse and log error, but continue to return any data we've collected so far
        const catalystError = parseError(error);
        this.log.error('Error fetching issues for variable', catalystError, { page, collectedSoFar: out.size });
        // If this is the first page and we have no data, propagate the error
        if (page === 0 && out.size === 0) {
          throw catalystError;
        }
        // Otherwise, return what we have so far
        break;
      }
    }

    return Array.from(out)
      .sort()
      .map((v) => ({ text: v, value: v }));
  }
}

export default DataSource;
