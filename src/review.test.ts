// review.test.ts: tests of the independent review of 1.4.0.
import { hasUserinfo, validateConfig, isPlainHttp } from './validation';
import { migrateQuery } from './migrations';
import { parseVariableQuery } from './variableQuery';

const at = String.fromCharCode(64);

describe('review: base URL with credentials', () => {
  it.each([
    `https://admin:12#3${at}h`, `https://admin:/x${at}h`, `\u0000https://admin:12/3${at}h`, `admin:12/3${at}h`, `admin:p/w${at}h`,
    `https://u:p${at}h`, `https:/u:p${at}h`, `https:u:p${at}h`, `https:\\\\u:p${at}h`, `\thttps://u:p${at}h`, `HTTPS://u${at}h`, `https://${at}h`,
    `https://u:p/w${at}h`, `https://u:p#w${at}h`, `u:p${at}h`, `//u:p${at}h`, `ht\ntps://u:p${at}h`, `https://u:p%40${at}h`,
    `https://admin:12/3${at}h`, `https://admin:44?x${at}h`,
  ])('rejects %j', (u) => {
    expect(hasUserinfo(u)).toBe(true);
  });
  it.each(['http://h', ' HTTP://h', 'http:\\\\h', 'h\nttp://h', '\u0000http://h'])('http needs the opt-in: %j', (u) => {
    expect(validateConfig({ baseUrl: u } as any).valid).toBe(false);
  });
  it.each([`ht\ntp://h`, '\u0000http://h', 'http:\\\\h', '\thttp://h'])('warns for http: %j', (u) => {
    expect(isPlainHttp(u)).toBe(true);
  });
  it.each([`https://h/a${at}b`, `https://h?q=a${at}b`, 'https://h:8443/dna', 'https://[::1]/dna'])('accepts %j', (u) => {
    expect(hasUserinfo(u)).toBe(false);
    expect(isPlainHttp(u)).toBe(false);
  });
});

describe('review: saved queries', () => {
  it('migration is idempotent and keeps the input', () => {
    const q: any = { refId: 'A', queryType: 'alerts', siteId: 'x', deviceId: '10.0.0.1', issueStatus: 'active', severity: 'p1', aiDriven: 'false', limit: 25, enrich: true };
    const copy = JSON.stringify(q);
    const once = migrateQuery(q);
    expect(JSON.stringify(q)).toBe(copy);
    expect(migrateQuery(once)).toEqual(once);
    expect(once).toMatchObject({ siteId: ['x'], networkDeviceIpAddress: '10.0.0.1', status: ['ACTIVE'], priority: ['P1'], aiDriven: 'false', limit: 25 });
  });
  it('variable forms', () => {
    expect(parseVariableQuery('sites(search:"a")b")')).toEqual({ type: 'sites', search: 'a")b' });
    expect(parseVariableQuery({ type: '__proto__' })).toBeUndefined();
    const t = Date.now();
    parseVariableQuery('sites(' + ' '.repeat(50000) + 'x');
    expect(Date.now() - t).toBeLessThan(1000);
  });
});
