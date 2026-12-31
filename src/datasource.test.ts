// datasource.test.ts: Unit tests for DataSource class
import { DataSource } from './datasource';
import { DataSourceInstanceSettings, CoreApp } from '@grafana/data';
import { CatalystJsonData, CatalystQuery } from './types';
import { getTemplateSrv } from '@grafana/runtime';

// Mock the template service
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getTemplateSrv: jest.fn(),
}));

describe('DataSource', () => {
  let datasource: DataSource;
  let mockInstanceSettings: DataSourceInstanceSettings<CatalystJsonData>;
  let mockTemplateSrv: any;

  beforeEach(() => {
    mockInstanceSettings = {
      id: 1,
      uid: 'test-uid',
      type: 'catalyst-datasource',
      name: 'Test Catalyst',
      meta: {} as any,
      jsonData: {
        baseUrl: 'https://catalyst.example.com',
        endpoint: 'alerts',
      },
      access: 'proxy',
      readOnly: false,
    };

    mockTemplateSrv = {
      replace: jest.fn((value) => value), // Default: no replacement
    };
    (getTemplateSrv as jest.Mock).mockReturnValue(mockTemplateSrv);

    datasource = new DataSource(mockInstanceSettings);
  });

  describe('constructor', () => {
    it('should initialize with instance settings', () => {
      expect(datasource.instanceSettings).toBe(mockInstanceSettings);
    });
  });

  describe('getDefaultQuery', () => {
    it('should return default query with alerts endpoint', () => {
      const query = datasource.getDefaultQuery(CoreApp.Dashboard);
      expect(query.queryType).toBe('alerts');
      expect(query.endpoint).toBe('alerts');
      expect(query.limit).toBe(100);
    });

    it('should use endpoint from config if available', () => {
      mockInstanceSettings.jsonData.endpoint = 'siteHealth';
      datasource = new DataSource(mockInstanceSettings);
      const query = datasource.getDefaultQuery(CoreApp.Dashboard);
      expect(query.queryType).toBe('siteHealth');
      expect(query.endpoint).toBe('siteHealth');
    });

    it('should default to alerts if no endpoint in config', () => {
      mockInstanceSettings.jsonData = {};
      datasource = new DataSource(mockInstanceSettings);
      const query = datasource.getDefaultQuery(CoreApp.Dashboard);
      expect(query.queryType).toBe('alerts');
      expect(query.endpoint).toBe('alerts');
    });
  });

  describe('filterQuery', () => {
    it('should return true for all queries', () => {
      const query: CatalystQuery = {
        refId: 'A',
        queryType: 'alerts',
      };
      expect(datasource.filterQuery(query)).toBe(true);
    });
  });

  describe('applyTemplateVariables', () => {
    it('should replace template variables in query fields', () => {
      mockTemplateSrv.replace = jest.fn((value) => {
        if (value === '$site') {
          return 'site-123';
        }
        if (value === '$device') {
          return 'device-456';
        }
        return value;
      });

      const query: CatalystQuery = {
        refId: 'A',
        queryType: 'alerts',
        siteId: ['$site'],
        networkDeviceId: '$device',
        networkDeviceIpAddress: '$ip',
        macAddress: '$mac',
      };

      const result = datasource.applyTemplateVariables(query, {});
      
  // The third argument turns multi-value variables into lists.
  expect(mockTemplateSrv.replace).toHaveBeenCalledWith('$site', {}, expect.any(Function));
  expect(mockTemplateSrv.replace).toHaveBeenCalledWith('$device', {}, expect.any(Function));
  expect(result.siteId).toEqual(['site-123']);
  expect(result.networkDeviceId).toBe('device-456');
  expect(mockTemplateSrv.replace).toHaveBeenCalledWith('$ip', {}, expect.any(Function));
    });

    // An empty text box or a query variable without options: all sites, not an error.
    it('removes the filter of a variable with an empty value', () => {
      mockTemplateSrv.replace = jest.fn((value) => (value === '$empty' ? '' : value));
      const result = datasource.applyTemplateVariables(
        { refId: 'A', queryType: 'alerts', siteId: ['$empty'], siteName: ['$empty', '$missing'], macAddress: '$empty' },
        {}
      );
      expect(result.siteId).toEqual([]);
      expect(result.siteName).toEqual(['$missing']);
      expect(result.macAddress).toBe('');
    });

    it('should handle undefined values', () => {
      const query: CatalystQuery = {
        refId: 'A',
        queryType: 'alerts',
      };

      const result = datasource.applyTemplateVariables(query, {});
      
      expect(result.siteId).toBeUndefined();
      expect(result.networkDeviceId).toBeUndefined();
    });
  });

  describe('metricFindQuery', () => {
    it('should return priorities list', async () => {
      const result = await datasource.metricFindQuery({ type: 'priorities' });
      expect(result).toHaveLength(4);
      expect(result).toEqual([
        { text: 'P1', value: 'P1' },
        { text: 'P2', value: 'P2' },
        { text: 'P3', value: 'P3' },
        { text: 'P4', value: 'P4' },
      ]);
    });

    it('should return issue statuses list', async () => {
      const result = await datasource.metricFindQuery({ type: 'issueStatuses' });
      expect(result).toHaveLength(3);
      expect(result).toEqual([
        { text: 'ACTIVE', value: 'ACTIVE' },
        { text: 'IGNORED', value: 'IGNORED' },
        { text: 'RESOLVED', value: 'RESOLVED' },
      ]);
    });

    it('should default to priorities for undefined query', async () => {
      const result = await datasource.metricFindQuery(undefined);
      expect(result).toHaveLength(4);
      expect(result[0].value).toBe('P1');
    });

    it.each([
      ['priorities()', ['P1', 'P2', 'P3', 'P4']],
      ['priorities', ['P1', 'P2', 'P3', 'P4']],
      ['', ['P1', 'P2', 'P3', 'P4']],
      ['issueStatuses()', ['ACTIVE', 'IGNORED', 'RESOLVED']],
      ['sites()', ['building-a', 'warehouse']],
      ['sites(search:"building")', ['building-a']],
      ['nonsense()', []],
      ['[object Object]', []],
    ])('should accept the text form %j', async (text, expected) => {
      datasource.getResource = jest.fn().mockResolvedValue([
        { id: 'building-a', name: 'Building A' },
        { id: 'warehouse', name: 'Warehouse' },
      ]);
      const result = await datasource.metricFindQuery(text);
      expect(result.map((r) => r.value)).toEqual(expected);
    });

    it('should replace variables in the search text', async () => {
      mockTemplateSrv.replace = jest.fn((value) => (value === '$area' ? 'building' : value));
      datasource.getResource = jest.fn().mockResolvedValue([
        { id: 'building-a', name: 'Building A' },
        { id: 'warehouse', name: 'Warehouse' },
      ]);
      const result = await datasource.metricFindQuery({ type: 'sites', search: '$area' });
      expect(result.map((r) => r.value)).toEqual(['building-a']);
    });

    it('should handle unknown query type', async () => {
      const result = await datasource.metricFindQuery({ type: 'unknown' } as any);
      expect(result).toEqual([]);
    });
  });

  describe('sites variable', () => {
    const sites = [
      { id: 'u3', name: 'HQ', nameHierarchy: 'Global/Wien/HQ', type: 'building' },
      { id: 'u1', name: 'Global', type: 'global' },
      { id: 'u4', name: 'HQ', nameHierarchy: 'Global/Graz/HQ', type: 'building' },
    ];
    const run = (search?: string) => {
      datasource.getResource = jest.fn().mockResolvedValue(sites);
      return datasource.metricFindQuery({ type: 'sites', search });
    };

    it('shows full paths and returns IDs, sorted by path', async () => {
      expect(await run()).toEqual([
        { text: 'Global', value: 'u1' },
        { text: 'Global/Graz/HQ', value: 'u4' },
        { text: 'Global/Wien/HQ', value: 'u3' },
      ]);
      expect(datasource.getResource).toHaveBeenCalledTimes(1);
      expect(datasource.getResource).toHaveBeenCalledWith('sites');
    });

    it.each([
      ['wien', ['u3']],
      ['HQ', ['u4', 'u3']],
      ['U4', ['u4']], // an ID, as before 1.6.0
      ['none', []],
    ])('searches %s in the path', async (search, ids) => {
      expect((await run(search)).map((v) => v.value)).toEqual(ids);
    });

    it('reports a failure', async () => {
      datasource.getResource = jest.fn().mockRejectedValue(new Error('Network error'));
      await expect(datasource.metricFindQuery({ type: 'sites' })).rejects.toThrow();
    });
  });

  describe('devices and macs variables', () => {
    const mac = (n: number) => `00:00:00:00:00:${String(n).padStart(2, '0')}`;
    const client = (n: number) => ({ entityType: 'client', entityId: mac(n) });
    let getResource: jest.Mock;
    beforeEach(() => {
      datasource.getResource = getResource = jest.fn();
    });
    const params = () => getResource.mock.calls.map(([path]) => new URLSearchParams(path.split('?')[1]));

    // Entity types and IDs as in the 3.1.6 specification (ADR-0012).
    const issues = [
      { entityType: 'network device', entityId: 'dev-2' },
      { entityType: 'Network Device', entityId: 'dev-1' },
      { entityType: 'network device', entityId: 'dev-1' },
      { entityType: 'network device', entityId: 'A0:B1:C2:D3:E4:F5' }, // access point
      { entityType: 'client', entityId: '68:ca:e4:79:3f:20' },
      { entityType: 'sensor', entityId: 'sensor-1' },
      { entityType: 'application', entityId: 'app' },
      { entityType: 'client' },
      { deviceId: 'not a field of the API' },
    ];

    it.each([
      ['devices', undefined, ['dev-1', 'dev-2']],
      ['devices', 'DEV-2', ['dev-2']],
      ['macs', undefined, ['68:ca:e4:79:3f:20', 'A0:B1:C2:D3:E4:F5']],
      ['macs', 'a0:b1', ['A0:B1:C2:D3:E4:F5']],
    ] as const)('%s, search %s', async (type, search, expected) => {
      getResource.mockResolvedValue({ response: issues });
      expect((await datasource.metricFindQuery({ type, search })).map((v) => v.value)).toEqual(expected);
    });

    it('handles an empty answer and a plain list', async () => {
      getResource.mockResolvedValueOnce({ response: [] }).mockResolvedValueOnce([client(1)]);
      expect(await datasource.metricFindQuery({ type: 'macs' })).toEqual([]);
      expect(await datasource.metricFindQuery({ type: 'macs' })).toHaveLength(1);
    });

    it('uses the time range of the variable, but at least 24 hours', async () => {
      getResource.mockResolvedValue({ response: [] });
      const day = 24 * 3600 * 1000;
      const to = 1_760_000_000_000;
      for (const [hours, days] of [[1, 1], [72, 3], [365 * 24, 180]]) {
        getResource.mockClear();
        const range = { from: { valueOf: () => to - hours * 3600 * 1000 }, to: { valueOf: () => to } } as any;
        await datasource.metricFindQuery({ type: 'macs' }, { range });
        expect(params().map((p) => [Number(p.get('startTime')), Number(p.get('endTime'))])).toEqual([[to - days * day, to]]);
      }
    });

    it('should page within the API limits (limit <= 25, offset from 1)', async () => {
      getResource
        .mockResolvedValueOnce({ response: Array.from({ length: 25 }, (_, i) => client(i)) })
        .mockResolvedValueOnce({ response: [client(99)] });
      const result = await datasource.metricFindQuery({ type: 'macs' });
      expect(params().map((p) => [p.get('limit'), p.get('offset')])).toEqual([
        ['25', '1'],
        ['25', '26'],
      ]);
      expect(result).toHaveLength(26);
    });

    it('should handle errors and return data collected so far', async () => {
      getResource
        .mockResolvedValueOnce({ response: Array.from({ length: 25 }, (_, i) => client(i)) })
        .mockRejectedValue(new Error('Network error'));
      expect(await datasource.metricFindQuery({ type: 'macs' })).toHaveLength(25);
    });

    it('should throw error if first page fails', async () => {
      getResource.mockRejectedValue(new Error('Network error'));
      await expect(datasource.metricFindQuery({ type: 'macs' })).rejects.toThrow();
    });
  });

  describe('multi-value variables', () => {
    // Like Grafana: a format function gets the values, without it they become {a,b}.
    const values: Record<string, string | string[]> = { sites: ['s1', 's2'], one: 's3', none: '', macs: ['m1', 'm2'], types: ['area', 'floor'], star: '*' };
    beforeEach(() => {
      mockTemplateSrv.replace = jest.fn((text: string | undefined, _scoped: unknown, format?: any) =>
        (text ?? '').replace(/\$\{?(\w+)\}?/g, (match, name) => {
          if (name === 'all') {
            return '*'; // "All" with the custom value *: Grafana does not call the format function
          }
          const v = values[name];
          if (v === undefined) {
            return match;
          }
          return typeof format === 'function' ? format(v, {}, () => '') : Array.isArray(v) ? `{${v.join(',')}}` : v;
        })
      );
    });
    const apply = (q: Partial<CatalystQuery>) => datasource.applyTemplateVariables({ refId: 'A', queryType: 'alerts', ...q } as CatalystQuery, {});

    it.each(['siteId', 'siteName', 'priority', 'status', 'siteType', 'metrics'] as const)('%s becomes a list', (key) => {
      expect(apply({ [key]: ['$sites', '$one', 'x', 's1', '$none', '$missing'] })[key]).toEqual(['s1', 's2', 's3', 'x', '$missing']);
      expect(apply({ [key]: ['a-$sites'] })[key]).toEqual(['a-s1', 'a-s2']);
    });

    it.each(['networkDeviceId', 'networkDeviceIpAddress', 'macAddress', 'issueName'] as const)('%s becomes a text with commas', (key) => {
      expect(apply({ [key]: '$macs' })[key]).toBe('m1,m2');
      expect(apply({ [key]: ' x, $macs ' })[key]).toBe('x,m1,m2');
      expect(apply({ [key]: '$none' })[key]).toBe('');
      expect(apply({})[key]).toBeUndefined();
    });

    const lists = ['siteId', 'siteName', 'priority', 'status', 'siteType', 'metrics'] as const;
    const texts = ['networkDeviceId', 'networkDeviceIpAddress', 'macAddress', 'issueName'] as const;

    // ADR-0017. The site "*" shows no site health, as in 1.5.0, so "All" must not send it.
    it.each(lists)('"All" with the value * removes the filter %s', (key) => {
      for (const list of [['$all'], ['${all}'], ['x', '$all'], ['$all', '$sites']]) {
        expect(apply({ [key]: list })[key]).toEqual([]);
      }
    });

    it('"All" sites also removes the names', () => {
      expect(apply({ siteId: ['$all'], siteName: ['HQ'] })).toMatchObject({ siteId: [], siteName: [] });
    });

    it.each(lists)('a typed * stays in %s', (key) => {
      expect(apply({ [key]: ['*'] })[key]).toEqual(['*']);
      expect(apply({ [key]: ['*', 'x', '$star'] })[key]).toEqual(['*', 'x']);
    });

    it.each(texts)('%s with * is sent as it is', (key) => {
      for (const text of ['*', ' * ', 'x, *', '*,*', '68:*']) {
        expect(apply({ [key]: text })[key]).toBe(text);
      }
      expect(apply({ [key]: '$all' })[key]).toBe('*');
      expect(apply({ [key]: '$star' })[key]).toBe('*');
    });

    // Saved panels depend on it: see "HQ of Wien, also a name" in site_health_1.5.0.json.
    it('sends the labels of the picker as names, like 1.5.0', () => {
      expect(apply({ siteId: ['u4'], siteName: ['HQ'] })).toMatchObject({ siteId: ['u4'], siteName: ['HQ'] });
      expect(apply({ siteId: ['$one'], siteName: ['$one'] })).toMatchObject({ siteId: ['s3'], siteName: ['s3'] });
      expect(apply({ siteId: ['$none'], siteName: ['$none'] })).toMatchObject({ siteId: [], siteName: [] });
    });
  });
});
