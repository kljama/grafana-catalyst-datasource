// security.test.tsx: security properties of the frontend. Do not weaken them.
import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { DataSource } from './datasource';
import QueryEditor from './components/QueryEditor';
import VariableQueryEditor from './components/VariableQueryEditor';
import { ConfigEditor } from './components/ConfigEditor';
import { validateConfig } from './validation';

const mockReplace = jest.fn((v?: string) => v ?? '');
jest.mock('@grafana/runtime', () => ({
  DataSourceWithBackend: class {
    getResource = jest.fn();
  },
  getTemplateSrv: () => ({ replace: mockReplace }),
}));

const XSS = '"><img src=x onerror="window.__xss=1"><script>window.__xss=1</script>';
const newDs = () => new DataSource({ uid: 'u', jsonData: {} } as any);

describe('credentials and transport', () => {
  it('a base URL with user:password is rejected (jsonData is readable by every Viewer)', () => {
    expect(validateConfig({ baseUrl: 'https://user:pw@cc.example' }).valid).toBe(false);
  });

  it('a clear-text http base URL gives an error or a warning', () => {
    const { container } = render(
      <ConfigEditor
        options={{ jsonData: { baseUrl: 'http://cc.example' }, secureJsonFields: {}, secureJsonData: {} } as any}
        onOptionsChange={jest.fn()}
      />
    );
    const shown = /clear.?text|unencrypted|insecure|not encrypted/i.test(container.textContent ?? '');
    expect(shown || !validateConfig({ baseUrl: 'http://cc.example' }).valid).toBe(true);
  });
});

describe('hostile input', () => {
  it('a hostile variable value stays inside its own field', () => {
    mockReplace.mockImplementation((v?: string) => (v === '$x' ? 'a","limit":99999,"siteId":["b"]}&limit=9' : v ?? ''));
    const q = newDs().applyTemplateVariables({ refId: 'A', queryType: 'alerts', limit: 5, macAddress: '$x', siteId: ['$x'] } as any, {});
    const wire = JSON.parse(JSON.stringify(q));
    expect(wire.limit).toBe(5);
    expect(wire.siteId).toHaveLength(1);
    mockReplace.mockImplementation((v?: string) => v ?? '');
  });

  it('variable queries send fixed parameters only; search text is not sent', async () => {
    const ds = newDs();
    (ds.getResource as jest.Mock).mockResolvedValue({
      response: [{ entityType: 'client', entityId: XSS }, { entityType: 'client', entityId: { a: 1 } }, null],
    });
    const r = await ds.metricFindQuery({ type: 'macs', search: 'img' });
    expect(r).toEqual([{ text: XSS, value: XSS }]);
    const url = (ds.getResource as jest.Mock).mock.calls[0][0] as string;
    expect([...new URLSearchParams(url.split('?')[1]).keys()].sort()).toEqual(['endTime', 'limit', 'offset', 'startTime']);

    (ds.getResource as jest.Mock).mockClear().mockResolvedValue([{ id: 'x', name: XSS }]);
    expect(await ds.metricFindQuery({ type: 'sites', search: 'img' })).toEqual([{ text: XSS, value: 'x' }]);
    expect((ds.getResource as jest.Mock).mock.calls).toEqual([['sites']]);
  });

  it('editors render hostile saved queries and errors as text', async () => {
    const datasource = { getResource: jest.fn().mockRejectedValue({ data: { message: XSS } }) } as any;
    for (const queryType of ['assuranceIssues', 'siteHealth']) {
      const query = { refId: 'A', queryType, siteId: [XSS], siteName: [XSS], macAddress: XSS, parentSiteName: XSS, metrics: [XSS] } as any;
      const { container, unmount } = render(<QueryEditor query={query} onChange={jest.fn()} onRunQuery={jest.fn()} datasource={datasource} />);
      expect((await screen.findAllByText(XSS)).length).toBeGreaterThan(0);
      expect(container.querySelector('script, img[src="x"]')).toBeNull();
      unmount();
    }
    const v = render(<VariableQueryEditor query={{ type: 'sites', search: XSS }} onChange={jest.fn()} />);
    expect(v.container.querySelector('script, img[src="x"]')).toBeNull();
    expect((window as any).__xss).toBeUndefined();
  });

  it('the config editor writes credentials to secureJsonData only', () => {
    const onOptionsChange = jest.fn();
    render(
      <ConfigEditor
        options={{ jsonData: { baseUrl: 'https://cc' }, secureJsonFields: {}, secureJsonData: {} } as any}
        onOptionsChange={onOptionsChange}
      />
    );
    for (const ph of ['dnac-api-user', '••••••••', '(optional) Paste X-Auth-Token']) {
      fireEvent.change(screen.getByPlaceholderText(ph), { target: { value: 'SECRET' } });
    }
    expect(onOptionsChange).toHaveBeenCalledTimes(3);
    for (const [o] of onOptionsChange.mock.calls) {
      expect(JSON.stringify(o.jsonData)).not.toContain('SECRET');
      expect(JSON.stringify(o.secureJsonData)).toContain('SECRET');
    }
  });
});
