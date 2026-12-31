import { readFileSync } from 'fs';
import { join } from 'path';
import { migrateQuery, toStringList } from './migrations';
import { loadQueryFixtures } from './__fixtures__/queries';
import { DEFAULT_ISSUE_LIMIT, DEFAULT_QUERY, MAX_ISSUE_LIMIT, type CatalystQuery } from './types';

const fixtures = Object.fromEntries(loadQueryFixtures().map((f) => [f.name, f.query as unknown as CatalystQuery]));
const DEVICE_UUID = '00000000-0000-4000-8000-000000000101';

describe('toStringList', () => {
  it.each([
    [undefined, []],
    [null, []],
    ['', []],
    ['  ', []],
    ['site-1', ['site-1']],
    [
      ['a', '', ' b '],
      ['a', 'b'],
    ],
    [[1, 'a'], ['a']],
  ])('%p -> %p', (input, expected) => {
    expect(toStringList(input)).toEqual(expected);
  });
});

describe('migrateQuery', () => {
  it('turns a v1.0.x string siteId into a list', () => {
    expect(migrateQuery(fixtures['v1x-site-string']).siteId).toEqual(['00000000-0000-4000-8000-000000000004']);
  });

  it('turns empty site strings into empty lists', () => {
    const q = migrateQuery(fixtures['provisioned-empty-site-strings']);
    expect(q.siteId).toEqual([]);
    expect(q.siteName).toEqual([]);
  });

  it('keeps missing fields missing', () => {
    const q = migrateQuery(fixtures['v1x-no-filters']);
    expect(q).not.toHaveProperty('siteId');
    expect(q).not.toHaveProperty('status');
  });

  it('maps issueStatus to status and severity to priority', () => {
    const q = migrateQuery(fixtures['v1x-priority-status']);
    expect(q.status).toEqual(['ACTIVE']);
    expect(q).not.toHaveProperty('issueStatus');

    const alias = migrateQuery(fixtures['handedited-status-severity-alias']);
    expect(alias.status).toEqual(['RESOLVED']);
    expect(alias.priority).toEqual(['P3']);
    expect(alias).not.toHaveProperty('severity');
  });

  it('does not overwrite current fields with legacy ones', () => {
    const q = migrateQuery({ refId: 'A', queryType: 'alerts', status: ['RESOLVED'], issueStatus: 'ACTIVE' } as any);
    expect(q.status).toEqual(['RESOLVED']);
  });

  it('maps a deviceId to networkDeviceId or networkDeviceIpAddress and keeps other values', () => {
    const uuid = migrateQuery(fixtures['v1x-device-uuid']);
    expect(uuid.networkDeviceId).toBe(DEVICE_UUID);
    expect(uuid).not.toHaveProperty('deviceId');

    const ip = migrateQuery(fixtures['v1x-device-ip']);
    expect(ip.networkDeviceIpAddress).toBe('10.10.20.5');
    expect(ip).not.toHaveProperty('deviceId');

    expect(migrateQuery(fixtures['v1x-device-other']).deviceId).toBe('sw-wien-01');
  });

  it.each([
    ['2001:db8::1', true],
    ['::ffff:10.0.0.1', true],
    ['255.255.255.255', true],
    ['10.10.20.256', false],
    ['10.10.20', false],
    ['010.1.1.1', false],
    ['68:ca:e4:79:3f:20', false],
    ['fe80::1%eth0', false],
    ['$device', false],
  ])('deviceId %s is an IP address: %s', (deviceId, isIp) => {
    const q = migrateQuery({ refId: 'A', queryType: 'alerts', deviceId });
    expect(q.networkDeviceIpAddress).toBe(isIp ? deviceId : undefined);
    expect(q.deviceId).toBe(isIp ? undefined : deviceId);
  });

  it('keeps a current device IP over the legacy one', () => {
    const q = migrateQuery({ refId: 'A', queryType: 'alerts', deviceId: '10.0.0.1', networkDeviceIpAddress: '10.0.0.2' });
    expect(q.networkDeviceIpAddress).toBe('10.0.0.2');
    expect(q).not.toHaveProperty('deviceId');
  });

  it("converts aiDriven 'true' and keeps the explicit 'false'", () => {
    expect(migrateQuery(fixtures['v1x-aidriven-true']).aiDriven).toBe(true);
    expect(migrateQuery(fixtures['v1x-aidriven-false']).aiDriven).toBe('false');
  });

  it.each([
    [25, 25],
    [5000, 5000], // the backend reduces it and shows a notice
    ['50', 50],
    [25.5, 25],
    [null, undefined], // NaN of an emptied input, as saved by older versions
    [NaN, undefined],
    ['', undefined],
    ['$limit', undefined],
  ])('limit %p becomes %p', (saved, limit) => {
    const q = migrateQuery({ refId: 'A', queryType: 'alerts', limit: saved } as any);
    expect(q.limit).toBe(limit);
    expect('limit' in q).toBe(limit !== undefined);
  });

  it.each([
    ['BUILDING', ['building']],
    ['building, Area', ['building', 'area']],
    ['', []],
    [['Floor', '$type'], ['floor', '$type']],
  ])('site type %j becomes %j', (saved, siteType) => {
    expect(migrateQuery({ refId: 'A', queryType: 'siteHealth', siteType: saved } as any).siteType).toEqual(siteType);
  });

  it('turns lists of a text field into one text', () => {
    const q = migrateQuery({ refId: 'A', queryType: 'alerts', macAddress: ['a', 'b'], networkDeviceId: 'x' } as any);
    expect(q).toMatchObject({ macAddress: 'a, b', networkDeviceId: 'x' });
  });

  it('uses the same limits as the backend', () => {
    const go = readFileSync(join(__dirname, '../pkg/backend/limits.go'), 'utf8');
    expect(/\bdefaultIssueLimit\s*=\s*(\d+)/.exec(go)?.[1]).toBe(String(DEFAULT_ISSUE_LIMIT));
    expect(/\bmaxIssueLimit\s*=\s*(\d+)/.exec(go)?.[1]).toBe(String(MAX_ISSUE_LIMIT));
    expect(DEFAULT_QUERY.limit).toBe(DEFAULT_ISSUE_LIMIT);
  });

  it('does not modify its input', () => {
    const input = fixtures['v1x-site-string'];
    const before = JSON.stringify(input);
    migrateQuery(input);
    expect(JSON.stringify(input)).toBe(before);
  });

  it.each(Object.keys(fixtures))('%s: list fields are arrays or absent', (name) => {
    const q = migrateQuery(fixtures[name]) as unknown as Record<string, unknown>;
    for (const key of ['siteId', 'siteName', 'priority', 'status', 'metrics']) {
      expect(q[key] === undefined || Array.isArray(q[key])).toBe(true);
    }
  });
});
