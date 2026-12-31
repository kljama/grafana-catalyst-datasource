// validation.ts: checks of the data source settings in the editor. The backend checks them again.

import type { CatalystJsonData } from './types';

/** How long panels share a result. Same values as in pkg/backend/read_cache.go. */
export const DEFAULT_CACHE_SECONDS = 30;
export const MAX_CACHE_SECONDS = 300;

/** The text as a browser parses it: without tabs, line breaks and leading control characters. */
function asParsed(raw: string): string {
  // eslint-disable-next-line no-control-regex
  return raw.replace(/[\t\r\n]/g, '').replace(/^[\u0000-\u0020]+/, '');
}

/**
 * True if the URL contains user:password@. jsonData is readable by every Viewer,
 * so such a URL must never be saved (ADR-0004). A text with an "@" that is not a
 * valid URL counts too: a password with "/" or "#" makes the URL unparsable.
 * If the password starts with digits or "/", as in https://admin:12/3@host, the
 * URL is valid and "admin:12" looks like host and port. So an "@" anywhere after a
 * port counts as well; a real base URL has none.
 */
export function hasUserinfo(raw: string): boolean {
  // Browsers read "\" as "/".
  const text = asParsed(raw).trim();
  if (/^[^/\\?#]*[/\\]*[^/\\?#]*@/.test(text) || /^https?:[/\\]*[^/\\?#]*:\d*[/\\?#].*@/i.test(text)) {
    return true;
  }
  try {
    // Without a scheme, "admin:" of admin:pw@host is taken for one.
    return !/^https?:$/.test(new URL(text).protocol) && text.includes('@');
  } catch {
    return text.includes('@');
  }
}

/** True for a base URL that sends everything, including credentials, in clear text. */
export function isPlainHttp(raw?: string): boolean {
  return /^http:/i.test(asParsed(raw ?? ''));
}

/**
 * Validates the datasource configuration. Error texts never contain the URL.
 */
export function validateConfig(config: CatalystJsonData): { valid: boolean; errors: string[] } {
  const errors: string[] = [];

  // Base URL validation
  if (!config.baseUrl || config.baseUrl.trim() === '') {
    errors.push('Base URL is required');
  } else if (hasUserinfo(config.baseUrl)) {
    errors.push('Base URL must not contain a user name or password. Use the Username and Password fields');
  } else {
    try {
      const url = new URL(config.baseUrl);
      if (url.protocol !== 'https:' && url.protocol !== 'http:') {
        errors.push('Base URL must use HTTP or HTTPS protocol');
      } else if (url.protocol === 'http:' && !config.allowInsecureHttp) {
        errors.push('Base URL uses unencrypted http://. Use https://, or turn on "Allow unencrypted HTTP"');
      }
    } catch {
      errors.push('Base URL is not a valid URL');
    }
  }

  const seconds = config.cacheSeconds ?? DEFAULT_CACHE_SECONDS;
  if (!Number.isInteger(seconds) || seconds < 0 || seconds > MAX_CACHE_SECONDS) {
    errors.push(`Share results for must be a whole number from 0 to ${MAX_CACHE_SECONDS}`);
  }

  return {
    valid: errors.length === 0,
    errors,
  };
}
