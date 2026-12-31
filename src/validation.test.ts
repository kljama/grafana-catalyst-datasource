// validation.test.ts: Unit tests for validation utilities
import { hasUserinfo, validateConfig } from './validation';
import type { CatalystJsonData } from './types';

describe('validateConfig', () => {
  it('should validate a correct config', () => {
    const config: CatalystJsonData = {
      baseUrl: 'https://catalyst.example.com',
    };
    const result = validateConfig(config);
    expect(result.valid).toBe(true);
    expect(result.errors).toHaveLength(0);
  });

  it('should reject empty baseUrl', () => {
    const config: CatalystJsonData = {
      baseUrl: '',
    };
    const result = validateConfig(config);
    expect(result.valid).toBe(false);
    expect(result.errors).toContain('Base URL is required');
  });

  it('should reject missing baseUrl', () => {
    const config: CatalystJsonData = {};
    const result = validateConfig(config);
    expect(result.valid).toBe(false);
    expect(result.errors).toContain('Base URL is required');
  });

  it('should reject invalid URL format', () => {
    const config: CatalystJsonData = {
      baseUrl: 'not-a-valid-url',
    };
    const result = validateConfig(config);
    expect(result.valid).toBe(false);
    expect(result.errors).toContain('Base URL is not a valid URL');
  });

  it('should reject non-HTTP protocol', () => {
    const config: CatalystJsonData = {
      baseUrl: 'ftp://catalyst.example.com',
    };
    const result = validateConfig(config);
    expect(result.valid).toBe(false);
    expect(result.errors).toContain('Base URL must use HTTP or HTTPS protocol');
  });

  it('should accept an HTTP URL only with allowInsecureHttp', () => {
    const baseUrl = 'http://catalyst.example.com';
    expect(validateConfig({ baseUrl }).errors[0]).toContain('unencrypted');
    expect(validateConfig({ baseUrl, allowInsecureHttp: false }).valid).toBe(false);
    expect(validateConfig({ baseUrl, allowInsecureHttp: true }).valid).toBe(true);
  });

  it('should reject protocols that only start with http', () => {
    expect(validateConfig({ baseUrl: 'httpx://catalyst.example.com' }).valid).toBe(false);
  });

  it.each([
    'https://user:pw@cc.example',
    'https://user@cc.example',
    'https://@cc.example',
    ' HTTPS://user:pw@cc.example/dna',
    'https:\\\\user:pw@cc.example',
    'https:/\t/user:pw@cc.example',
    'user:pw@cc.example',
    'https://user:p/w@cc.example',
    'https://user:p#w@cc.example',
  ])('should reject credentials in the URL without repeating them: %j', (baseUrl) => {
    expect(hasUserinfo(baseUrl)).toBe(true);
    const { errors } = validateConfig({ baseUrl, allowInsecureHttp: true });
    expect(errors).toEqual(['Base URL must not contain a user name or password. Use the Username and Password fields']);
  });

  it.each(['https://cc.example', 'https://cc.example:8443/proxy', 'https://cc.example/a@b', 'https://cc.example/?q=a@b', ''])(
    'should not see credentials in %j',
    (baseUrl) => {
      expect(hasUserinfo(baseUrl)).toBe(false);
    }
  );

  it('should accept HTTPS URL', () => {
    const config: CatalystJsonData = {
      baseUrl: 'https://catalyst.example.com',
    };
    const result = validateConfig(config);
    expect(result.valid).toBe(true);
  });
});

describe('request settings', () => {
  const config = (extra: object) => ({ baseUrl: 'https://catalyst.example.com', ...extra }) as CatalystJsonData;

  it.each([
    {},
    { cacheSeconds: undefined },
    { cacheSeconds: null },
    { cacheSeconds: 0 },
    { cacheSeconds: 300 },
  ])('accepts %j', (extra) => {
    expect(validateConfig(config(extra)).errors).toEqual([]);
  });

  it.each([
    { cacheSeconds: 301 },
    { cacheSeconds: -1 },
    { cacheSeconds: 1.5 },
    { cacheSeconds: '30' },
  ])('rejects %j', (extra) => {
    expect(validateConfig(config(extra)).errors).toEqual(['Share results for must be a whole number from 0 to 300']);
  });
});
