// healthMetrics.ts: the metrics of site health queries. The value is the name of the
// column. The backend decides which API delivers it (pkg/backend/health_metrics.go).
import type { SelectableValue } from '@grafana/data';

const older = 'Older API only: not together with metrics of the summaries API or floors';
const newer = 'Summaries API: 1 request per 20 sites, at most 800 sites';

export const SITE_HEALTH_METRICS: Array<SelectableValue<string>> = [
  { label: 'Site Path', value: 'siteHierarchy', description: 'Tells sites with the same name apart' },
  { label: 'Site Type', value: 'siteType' },
  { label: 'Parent Site', value: 'parentSiteName' },
  { label: 'Issues (Total)', value: 'issueCount', description: newer },
  { label: 'Issues (P1)', value: 'p1IssueCount', description: newer },
  { label: 'Issues (P2)', value: 'p2IssueCount', description: newer },
  { label: 'Issues (P3)', value: 'p3IssueCount', description: newer },
  { label: 'Issues (P4)', value: 'p4IssueCount', description: newer },
  { label: 'Client Count (Total)', value: 'clientCount' },
  { label: 'Total Clients (numberOfClients)', value: 'numberOfClients' },
  { label: 'Connected Wired Clients (numberOfWiredClients)', value: 'numberOfWiredClients' },
  { label: 'Total Connected Wired Clients', value: 'totalNumberOfConnectedWiredClients' },
  { label: 'Active Wireless Clients (numberOfWirelessClients)', value: 'numberOfWirelessClients' },
  { label: 'Total Active Wireless Clients', value: 'totalNumberOfActiveWirelessClients' },
  { label: 'Clients (Good)', value: 'clientGoodHealthCount', description: newer },
  { label: 'Wired Clients (Good)', value: 'wiredGoodClients' },
  { label: 'Wireless Clients (Good)', value: 'wirelessGoodClients' },
  { label: 'Healthy Clients %', value: 'healthyClientsPercentage' },
  { label: 'Healthy Wired Clients %', value: 'wiredClientGoodHealthPercentage', description: newer },
  { label: 'Healthy Wireless Clients %', value: 'wirelessClientGoodHealthPercentage', description: newer },
  { label: 'Client Data Usage (bytes)', value: 'clientDataUsage', description: newer },
  { label: 'Number of Network Devices', value: 'numberOfNetworkDevice' },
  { label: 'Network Devices (Good)', value: 'overallGoodDevices' },
  { label: 'Healthy Network Device %', value: 'healthyNetworkDevicePercentage' },
  { label: 'Access Devices (Total)', value: 'accessTotalCount' },
  { label: 'Access Devices (Good)', value: 'accessGoodCount' },
  { label: 'Healthy Access Devices %', value: 'accessDeviceGoodHealthPercentage', description: newer },
  { label: 'Core Devices (Total)', value: 'coreTotalCount' },
  { label: 'Core Devices (Good)', value: 'coreGoodCount' },
  { label: 'Healthy Core Devices %', value: 'coreDeviceGoodHealthPercentage', description: newer },
  { label: 'Distribution Devices (Total)', value: 'distributionTotalCount' },
  { label: 'Distribution Devices (Good)', value: 'distributionGoodCount' },
  { label: 'Healthy Distribution Devices %', value: 'distributionDeviceGoodHealthPercentage', description: newer },
  { label: 'Routers (Total)', value: 'routerTotalCount' },
  { label: 'Routers (Good)', value: 'routerGoodCount' },
  { label: 'Healthy Routers %', value: 'routerDeviceGoodHealthPercentage', description: newer },
  { label: 'Switch Devices (Total)', value: 'switchDeviceTotalCount' },
  { label: 'Switch Devices (Good)', value: 'switchDeviceGoodCount' },
  { label: 'Healthy Switch Devices %', value: 'switchDeviceGoodHealthPercentage', description: newer },
  { label: 'AP Devices (Total)', value: 'apDeviceTotalCount' },
  { label: 'AP Devices (Good)', value: 'apDeviceGoodCount' },
  { label: 'Healthy AP Devices %', value: 'apDeviceGoodHealthPercentage', description: newer },
  { label: 'WLC Devices (Total)', value: 'wlcDeviceTotalCount' },
  { label: 'WLC Devices (Good)', value: 'wlcDeviceGoodCount' },
  { label: 'Healthy WLC Devices %', value: 'wlcDeviceGoodHealthPercentage', description: newer },
  { label: 'Wired Client Health', value: 'clientHealthWired', description: older },
  { label: 'Wireless Client Health', value: 'clientHealthWireless', description: older },
  { label: 'Network Health Average', value: 'networkHealthAverage', description: older },
  { label: 'Network Health (Access)', value: 'networkHealthAccess', description: older },
  { label: 'Network Health (Core)', value: 'networkHealthCore', description: older },
  { label: 'Network Health (AP)', value: 'networkHealthAP', description: older },
  { label: 'Network Health (WLC)', value: 'networkHealthWLC', description: older },
  { label: 'Network Health (Switch)', value: 'networkHealthSwitch', description: older },
];

/**
 * Metrics of a new site health query, all from the older API: it needs fewer requests and has no
 * limit of 800 sites. A query without metrics shows all columns of that API.
 */
export const DEFAULT_HEALTH_METRICS = [
  'siteType',
  'parentSiteName',
  'clientCount',
  'healthyClientsPercentage',
  'numberOfNetworkDevice',
  'healthyNetworkDevicePercentage',
];
