// validation.ts: Configuration and query validation utilities
// Provides validation functions to ensure proper configuration before API calls

import { ConfigurationError } from './errors';
import { MAX_ISSUE_LIMIT, type CatalystJsonData, type CatalystQuery } from './types';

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

  return {
    valid: errors.length === 0,
    errors,
  };
}

/**
 * Validates a query before execution
 */
export function validateQuery(query: CatalystQuery): { valid: boolean; errors: string[] } {
  const errors: string[] = [];

  // Check query type
  if (!query.queryType) {
    errors.push('Query type is required');
  }

  // Validate limit if provided
  if (query.limit !== undefined && query.limit !== null) {
    if (query.limit < 1) {
      errors.push('Limit must be greater than 0');
    }
    if (query.limit > MAX_ISSUE_LIMIT) {
      errors.push(`Limit must be less than or equal to ${MAX_ISSUE_LIMIT}`);
    }
  }

  // Validate priority values
  if (query.priority && query.priority.length > 0) {
    const validPriorities = ['P1', 'P2', 'P3', 'P4'];
    const invalid = query.priority.filter((p) => !validPriorities.includes(p));
    if (invalid.length > 0) {
      errors.push(`Invalid priority values: ${invalid.join(', ')}`);
    }
  }

  // Validate status values
  if (query.status && query.status.length > 0) {
    const validStatuses = ['ACTIVE', 'RESOLVED', 'IGNORED'];
    const invalid = query.status.filter((s) => !validStatuses.includes(s));
    if (invalid.length > 0) {
      errors.push(`Invalid status values: ${invalid.join(', ')}`);
    }
  }

  return {
    valid: errors.length === 0,
    errors,
  };
}

/**
 * Throws ConfigurationError if validation fails
 */
export function assertValidConfig(config: CatalystJsonData): void {
  const result = validateConfig(config);
  if (!result.valid) {
    throw new ConfigurationError(
      `Invalid configuration: ${result.errors.join(', ')}`,
      'Please fix the configuration errors in the datasource settings.'
    );
  }
}

/**
 * Throws ConfigurationError if query validation fails
 */
export function assertValidQuery(query: CatalystQuery): void {
  const result = validateQuery(query);
  if (!result.valid) {
    throw new ConfigurationError(
      `Invalid query: ${result.errors.join(', ')}`,
      'Please correct the query parameters and try again.'
    );
  }
}
