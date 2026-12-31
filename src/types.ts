import type { DataQuery, DataSourceJsonData } from '@grafana/data';

/**
 * The only query type supported in this version of the plugin.
 * This corresponds to fetching issues/alerts from the Catalyst Center API.
 */
// Allow both legacy 'alerts' name and the API name 'assuranceIssues' for compatibility
export type QueryType = 'alerts' | 'assuranceIssues' | 'siteHealth';

// Define specific, strict types for query parameters to improve type safety.
// Keep the canonical values uppercase as used across tests and UI (P1..P4)
export type CatalystPriority = 'P1' | 'P2' | 'P3' | 'P4';
export type CatalystIssueStatus = 'ACTIVE' | 'RESOLVED' | 'IGNORED';

/**
 * Represents the query structure that is sent from the frontend query editor
 * to the backend.
 */
export interface CatalystQuery extends DataQuery {
  queryType: QueryType;
  endpoint?: 'alerts' | 'siteHealth' | 'issues';
  limit?: number;
  /** CatalystPriority, or a dashboard variable. */
  priority?: string[];
  /** CatalystIssueStatus, or a dashboard variable. */
  status?: string[];
  /** Text with one or more values, separated by commas. Also networkDeviceIpAddress, macAddress and issueName. */
  networkDeviceId?: string;
  /** Management IP of the device; also holds the IP that v1.0.x saved in deviceId. */
  networkDeviceIpAddress?: string;
  macAddress?: string;
  siteId?: string[];
  issueName?: string;
  // Reserved for future performance-intensive lookups (e.g., full device details)
  enrich?: boolean;
  /** area, building, floor. Older versions saved one text, for example BUILDING. */
  siteType?: string[];
  parentSiteName?: string;
  siteName?: string[];
  parentSiteId?: string;
  metrics?: string[];
  /**
   * true: only AI-driven issues; false or undefined: no filter.
   * The text 'false': only issues that are not AI-driven.
   */
  aiDriven?: boolean | 'false';
  /** The same values as aiDriven. */
  isGlobal?: boolean | 'false';
  /** Legacy device filter saved by v1.0.x; see migrateQuery. */
  deviceId?: string;
}

/** One entry of the resource "sites". Global has no nameHierarchy. */
export interface CatalystSite {
  id: string;
  name: string;
  nameHierarchy?: string;
  type?: string;
}

/** Issues of a query without a limit, and the most per query. Same values as in pkg/backend/limits.go. */
export const DEFAULT_ISSUE_LIMIT = 100;
export const MAX_ISSUE_LIMIT = 1000;

/**
 * Defines the default values for a new query in the query editor.
 */
export const DEFAULT_QUERY: Partial<CatalystQuery> = {
  queryType: 'assuranceIssues',
  limit: DEFAULT_ISSUE_LIMIT,
  priority: [],
  status: [],
  networkDeviceId: '',
  macAddress: '',
  siteId: [],
  issueName: '',
  enrich: false,
  siteType: [],
  parentSiteName: '',
  siteName: [],
  parentSiteId: '',
  metrics: [],
  aiDriven: false,
  isGlobal: false,
};

/**
 * Represents the non-sensitive configuration data for the datasource instance,
 * stored as JSON in the Grafana database.
 */
export interface CatalystJsonData extends DataSourceJsonData {
  /**
   * The base URL of the Catalyst Center API.
   * Example: https://catalyst.example.com
   */
  baseUrl?: string;
  /**
   * The selected API endpoint for queries (e.g., 'alerts', 'siteHealth').
   */
  endpoint?: string;

  /**
   * If true, the backend will not verify the TLS certificate of the API endpoint.
   * This is intended for development or lab environments with self-signed certs.
   */
  insecureSkipVerify?: boolean;

  /**
   * Must be true for an http:// base URL. Credentials and tokens are then sent
   * in clear text. Default: false.
   */
  allowInsecureHttp?: boolean;

  /** If true, the certificate is verified against secureJsonData.tlsCACert. */
  tlsAuthWithCACert?: boolean;

  /** Name expected in the server certificate, if it differs from the host in baseUrl. */
  serverName?: string;
}

/**
 * Represents the sensitive configuration data for the datasource instance.
 * These values are encrypted by Grafana and stored in secureJsonData.
 */
export interface CatalystSecureJsonData {
  username?: string;
  password?: string;
  /**
   * An optional, manually provided authentication token (X-Auth-Token).
   * If this is set, the backend will use it directly and bypass the
   * username/password authentication flow.
   */
  apiToken?: string;
  /** CA certificate(s) in PEM format, used when jsonData.tlsAuthWithCACert is true. */
  tlsCACert?: string;
}

/**
 * Defines the structure of queries used in the template variable editor.
 * Each type corresponds to a function that can be called to populate a variable.
 */
export type CatalystVariableQuery =
  | { type: 'priorities' }
  | { type: 'issueStatuses' }
  | { type: 'sites'; search?: string }
  | { type: 'devices'; search?: string }
  | { type: 'macs'; search?: string };
