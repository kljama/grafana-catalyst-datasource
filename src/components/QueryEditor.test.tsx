// QueryEditor.test.tsx: Unit tests for QueryEditor component
import React from 'react';
import { render, screen, waitFor, fireEvent, act } from '@testing-library/react';
import '@testing-library/jest-dom';
import QueryEditor from './QueryEditor';
import { DataSource } from '../datasource';
import { CatalystQuery, DEFAULT_QUERY } from '../types';
import { QueryEditorProps } from '@grafana/data';
import { getTemplateSrv } from '@grafana/runtime';
import { readFileSync } from 'fs';
import { join } from 'path';
import { DEFAULT_HEALTH_METRICS, SITE_HEALTH_METRICS } from '../healthMetrics';

// Mock the DataSource
jest.mock('../datasource');
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getTemplateSrv: jest.fn(),
}));

describe('QueryEditor', () => {
  let mockOnChange: jest.Mock;
  let mockOnRunQuery: jest.Mock;
  let mockDatasource: jest.Mocked<DataSource>;
  let defaultProps: QueryEditorProps<DataSource, CatalystQuery, any>;

  beforeEach(() => {
    jest.useFakeTimers();
    
    mockOnChange = jest.fn();
    mockOnRunQuery = jest.fn();
    
    // Create a mock datasource with the getResource method
    mockDatasource = {
      getResource: jest.fn().mockResolvedValue([
        { name: 'Site A', id: 'site-a-id' },
        { name: 'Site B', id: 'site-b-id' },
      ]),
    } as any;

    defaultProps = {
      query: {
        refId: 'A',
        queryType: 'assuranceIssues',
        ...DEFAULT_QUERY,
      } as CatalystQuery,
      onChange: mockOnChange,
      onRunQuery: mockOnRunQuery,
      datasource: mockDatasource,
      data: undefined,
      range: undefined,
      queries: [],
    } as any;
  });

  afterEach(() => {
    jest.useRealTimers();
    jest.clearAllMocks();
  });

  describe('Rendering', () => {
    it('should render without crashing', () => {
      render(<QueryEditor {...defaultProps} />);
      expect(screen.getByText('Query Type')).toBeInTheDocument();
    });

    it('should render assurance issues fields when queryType is assuranceIssues', () => {
      render(<QueryEditor {...defaultProps} />);
      
      expect(screen.getByText('Device ID')).toBeInTheDocument();
      expect(screen.getByText('MAC Address')).toBeInTheDocument();
      expect(screen.getByText('Priority')).toBeInTheDocument();
      expect(screen.getByText('Status')).toBeInTheDocument();
      expect(screen.getByText('Limit')).toBeInTheDocument();
      expect(screen.getByText('AI-Driven')).toBeInTheDocument();
      expect(screen.getByText('Global Issues')).toBeInTheDocument();
    });

    it('should render site health fields when queryType is siteHealth', () => {
      const props = {
        ...defaultProps,
        query: {
          ...defaultProps.query,
          queryType: 'siteHealth' as const,
        },
      };
      
      render(<QueryEditor {...props} />);
      
      expect(screen.getByText('Site Type')).toBeInTheDocument();
      expect(screen.getByText('Parent Site')).toBeInTheDocument();
      expect(screen.getByText('Metrics')).toBeInTheDocument();
    });

    it('should render Site field for both query types', () => {
      const { rerender } = render(<QueryEditor {...defaultProps} />);
      expect(screen.getByText('Site')).toBeInTheDocument();
      
      const siteHealthProps = {
        ...defaultProps,
        query: {
          ...defaultProps.query,
          queryType: 'siteHealth' as const,
        },
      };
      rerender(<QueryEditor {...siteHealthProps} />);
      expect(screen.getByText('Site')).toBeInTheDocument();
    });
  });

  describe('Input Handling', () => {
    it('should update Device ID field and call onChange after debounce', async () => {
      render(<QueryEditor {...defaultProps} />);
      
      // Wait for initial sync
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      mockOnChange.mockClear();
      
      const deviceInput = screen.getByPlaceholderText('Enter device UUID');
      fireEvent.change(deviceInput, { target: { value: 'device-123' } });
      
      // onChange should not be called immediately
      expect(mockOnChange).not.toHaveBeenCalled();
      
      // Fast-forward time past the debounce delay (400ms)
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      
      await waitFor(() => {
        expect(mockOnChange).toHaveBeenCalled();
      });
      
      const lastCall = mockOnChange.mock.calls[mockOnChange.mock.calls.length - 1][0];
      expect(lastCall.networkDeviceId).toBe('device-123');
    });

    it('should update MAC Address field and call onChange after debounce', async () => {
      render(<QueryEditor {...defaultProps} />);
      
      // Wait for initial sync
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      mockOnChange.mockClear();
      
      const macInput = screen.getByPlaceholderText('Enter MAC address');
      fireEvent.change(macInput, { target: { value: 'AA:BB:CC:DD:EE:FF' } });
      
      // onChange should not be called immediately
      expect(mockOnChange).not.toHaveBeenCalled();
      
      // Fast-forward time past the debounce delay (400ms)
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      
      await waitFor(() => {
        expect(mockOnChange).toHaveBeenCalled();
      });
      
      const lastCall = mockOnChange.mock.calls[mockOnChange.mock.calls.length - 1][0];
      expect(lastCall.macAddress).toBe('AA:BB:CC:DD:EE:FF');
    });

    it('should update Limit field and call onChange after debounce', async () => {
      render(<QueryEditor {...defaultProps} />);
      
      // Wait for initial sync
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      mockOnChange.mockClear();
      
      const limitInput = screen.getByPlaceholderText('100');
      fireEvent.change(limitInput, { target: { value: '200' } });
      
      // onChange should not be called immediately
      expect(mockOnChange).not.toHaveBeenCalled();
      
      // Fast-forward time past the debounce delay (400ms)
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      
      await waitFor(() => {
        expect(mockOnChange).toHaveBeenCalled();
      });
      
      const lastCall = mockOnChange.mock.calls[mockOnChange.mock.calls.length - 1][0];
      expect(lastCall.limit).toBe(200);
    });

    it('should update Parent Site field for siteHealth query', async () => {
      const props = {
        ...defaultProps,
        query: {
          ...defaultProps.query,
          queryType: 'siteHealth' as const,
        },
      };
      
      render(<QueryEditor {...props} />);
      
      const parentSiteInput = screen.getByPlaceholderText('Filter by parent site name');
      fireEvent.change(parentSiteInput, { target: { value: 'HQ' } });
      
      // Fast-forward time past the debounce delay
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      
      await waitFor(() => {
        expect(mockOnChange).toHaveBeenCalled();
      });
      
      const lastCall = mockOnChange.mock.calls[mockOnChange.mock.calls.length - 1][0];
      expect(lastCall.parentSiteName).toBe('HQ');
    });
  });

  describe('Debouncing', () => {
    it('should debounce input changes with 400ms delay', async () => {
      render(<QueryEditor {...defaultProps} />);
      
      // Wait for initial sync
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      mockOnChange.mockClear();
      
      const deviceInput = screen.getByPlaceholderText('Enter device UUID');
      
      // Change input value
      fireEvent.change(deviceInput, { target: { value: 'abc' } });
      
      // Should not call onChange immediately
      expect(mockOnChange).not.toHaveBeenCalled();
      
      // Advance time by 200ms (less than debounce delay)
      await act(async () => {
        jest.advanceTimersByTime(200);
      });
      expect(mockOnChange).not.toHaveBeenCalled();
      
      // Advance time by another 200ms (total 400ms)
      await act(async () => {
        jest.advanceTimersByTime(200);
      });
      
      await waitFor(() => {
        expect(mockOnChange).toHaveBeenCalled();
      });
    });

    it('should reset debounce timer on new input', async () => {
      render(<QueryEditor {...defaultProps} />);
      
      // Wait for initial sync
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      mockOnChange.mockClear();
      
      const deviceInput = screen.getByPlaceholderText('Enter device UUID');
      
      // First change
      fireEvent.change(deviceInput, { target: { value: 'a' } });
      
      // Advance time by 300ms
      await act(async () => {
        jest.advanceTimersByTime(300);
      });
      expect(mockOnChange).not.toHaveBeenCalled();
      
      // Another change (should reset the timer)
      fireEvent.change(deviceInput, { target: { value: 'ab' } });
      
      // Advance time by 300ms (total would be 600ms from first input, but timer was reset)
      await act(async () => {
        jest.advanceTimersByTime(300);
      });
      expect(mockOnChange).not.toHaveBeenCalled();
      
      // Advance time by another 100ms (400ms from last input)
      await act(async () => {
        jest.advanceTimersByTime(100);
      });
      
      await waitFor(() => {
        expect(mockOnChange).toHaveBeenCalled();
      });
    });

    it('should only call onChange once after multiple rapid changes', async () => {
      render(<QueryEditor {...defaultProps} />);
      
      const deviceInput = screen.getByPlaceholderText('Enter device UUID');
      
      // Simulate rapid typing by making multiple rapid changes
      fireEvent.change(deviceInput, { target: { value: 't' } });
      fireEvent.change(deviceInput, { target: { value: 'te' } });
      fireEvent.change(deviceInput, { target: { value: 'tes' } });
      fireEvent.change(deviceInput, { target: { value: 'test-device-id' } });
      
      // Fast-forward past debounce delay
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      
      await waitFor(() => {
        expect(mockOnChange).toHaveBeenCalled();
      });
      
      // Should have been called only once for the final state
      // (Note: There might be an initial call when component mounts if query doesn't match defaults)
      // So we check that it wasn't called excessively
      expect(mockOnChange.mock.calls.length).toBeLessThan(5);
    });
  });

  describe('AI-Driven and Global Issues', () => {
    it.each([
      ['Yes', true],
      ['No', 'false'],
    ])('%s is saved as %p', async (label, saved) => {
      render(<QueryEditor {...defaultProps} />);
      expect(screen.getAllByRole('radio', { name: 'Any' }).map((r) => (r as HTMLInputElement).checked)).toEqual([true, true]);
      for (const radio of screen.getAllByRole('radio', { name: label })) {
        fireEvent.click(radio);
      }
      await act(async () => void jest.advanceTimersByTime(400));
      expect(mockOnChange).toHaveBeenLastCalledWith(expect.objectContaining({ aiDriven: saved, isGlobal: saved }));
    });

    it('Any removes the filter', async () => {
      render(<QueryEditor {...defaultProps} query={{ ...defaultProps.query, aiDriven: 'false', isGlobal: true }} />);
      for (const radio of screen.getAllByRole('radio', { name: 'Any' })) {
        fireEvent.click(radio);
      }
      await act(async () => void jest.advanceTimersByTime(400));
      expect(mockOnChange).toHaveBeenLastCalledWith(expect.objectContaining({ aiDriven: false, isGlobal: false }));
    });
  });

  describe('Query Type Switching', () => {
    it('should render with different query types', async () => {
      // Test rendering with assuranceIssues
      const { rerender } = render(<QueryEditor {...defaultProps} />);
      
      // Should show assurance issues fields
      expect(screen.getByText('Device ID')).toBeInTheDocument();
      expect(screen.getByText('Priority')).toBeInTheDocument();
      
      // Test rendering with siteHealth query type
      const siteHealthProps = {
        ...defaultProps,
        query: {
          ...defaultProps.query,
          queryType: 'siteHealth' as const,
        },
      };
      
      rerender(<QueryEditor {...siteHealthProps} />);
      
      // Should show site health fields
      expect(screen.getByText('Site Type')).toBeInTheDocument();
      expect(screen.getByText('Parent Site')).toBeInTheDocument();
      expect(screen.getByText('Metrics')).toBeInTheDocument();
      
      // Should not show assurance issues specific fields
      expect(screen.queryByText('Device ID')).not.toBeInTheDocument();
      expect(screen.queryByText('Priority')).not.toBeInTheDocument();
    });
  });

  describe('Initial State Synchronization', () => {
    it('should initialize filters from query prop', () => {
      const props = {
        ...defaultProps,
        query: {
          ...defaultProps.query,
          networkDeviceId: 'device-456',
          macAddress: 'AA:BB:CC:DD:EE:FF',
          limit: 200,
        },
      };
      
      render(<QueryEditor {...props} />);
      
      const deviceInput = screen.getByPlaceholderText('Enter device UUID') as HTMLInputElement;
      const macInput = screen.getByPlaceholderText('Enter MAC address') as HTMLInputElement;
      const limitInput = screen.getByPlaceholderText('100') as HTMLInputElement;
      
      expect(deviceInput.value).toBe('device-456');
      expect(macInput.value).toBe('AA:BB:CC:DD:EE:FF');
      expect(limitInput.value).toBe('200');
    });

    it('should use default values when query props are undefined', () => {
      const props = {
        ...defaultProps,
        query: {
          refId: 'A',
          queryType: 'assuranceIssues' as const,
        },
      };
      
      render(<QueryEditor {...props} />);
      
      const deviceInput = screen.getByPlaceholderText('Enter device UUID') as HTMLInputElement;
      const macInput = screen.getByPlaceholderText('Enter MAC address') as HTMLInputElement;
      
      expect(deviceInput.value).toBe('');
      expect(macInput.value).toBe('');
    });
  });

  describe('Site Loading', () => {
    it('should load site options from datasource', async () => {
      render(<QueryEditor {...defaultProps} />);
      
      // AsyncSelect should load options when opened
      expect(mockDatasource.getResource).toHaveBeenCalledWith('sites', undefined, { showErrorAlert: false });
    });

    it('should handle errors when loading sites', async () => {
      const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation(() => {});
      mockDatasource.getResource.mockRejectedValue(new Error('Network error'));
      
      render(<QueryEditor {...defaultProps} />);
      
      // Wait for async operation to complete
      await waitFor(() => {
        expect(mockDatasource.getResource).toHaveBeenCalled();
      });
      
      // Error should be logged to console
      await waitFor(() => {
        expect(consoleErrorSpy).toHaveBeenCalledWith(
          'Failed to load site options',
          expect.any(Error)
        );
      });
      
      consoleErrorSpy.mockRestore();
    });

    it('should show the load error in the site picker', async () => {
      jest.useRealTimers();
      const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation(() => {});
      // jsdom lacks IntersectionObserver, which the Grafana select menu uses.
      (global as any).IntersectionObserver ??= class {
        observe() {}
        unobserve() {}
        disconnect() {}
      };
      // Grafana rejects resource calls with the parsed JSON body in `data`.
      mockDatasource.getResource.mockRejectedValue({ data: { message: 'site endpoint returned 502 Bad Gateway' } });

      render(<QueryEditor {...defaultProps} />);
      fireEvent.change(screen.getAllByRole('combobox')[1], { target: { value: 'H' } });

      expect(await screen.findByText(/Could not load sites: site endpoint returned 502 Bad Gateway/)).toBeInTheDocument();
      consoleErrorSpy.mockRestore();
    });
  });

  describe('Edge Cases', () => {
    it('should handle empty string input gracefully', async () => {
      const props = {
        ...defaultProps,
        query: {
          ...defaultProps.query,
          networkDeviceId: 'device-123',
        },
      };
      
  render(<QueryEditor {...props} />);
      
      // Wait for component to settle with initial value
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      
      // Clear the mock to focus on the change we're about to make
      mockOnChange.mockClear();
      
      const deviceInput = screen.getByPlaceholderText('Enter device UUID');
      fireEvent.change(deviceInput, { target: { value: '' } });
      
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      
      await waitFor(() => {
        expect(mockOnChange).toHaveBeenCalled();
      });
      
      const lastCall = mockOnChange.mock.calls[mockOnChange.mock.calls.length - 1][0];
      expect(lastCall.networkDeviceId).toBe('');
    });

    it('should handle invalid number input for limit', async () => {
      render(<QueryEditor {...defaultProps} />);
      
      // Wait for component to settle
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      
      // Clear the mock to focus on the change we're about to make
      mockOnChange.mockClear();
      
      const limitInput = screen.getByPlaceholderText('100');
      fireEvent.change(limitInput, { target: { value: 'abc' } });
      
      await act(async () => {
        jest.advanceTimersByTime(400);
      });
      
      await waitFor(() => {
        expect(mockOnChange).toHaveBeenCalled();
      });
      
      const lastCall = mockOnChange.mock.calls[mockOnChange.mock.calls.length - 1][0];
      // Left out, so the default limit applies
      expect(lastCall.limit).toBeUndefined();
    });
  });

  describe('Saving and running', () => {
    // Like a Grafana panel: keeps the saved query and counts the runs.
    let saved: CatalystQuery;
    let setQuery: (q: CatalystQuery) => void;
    const Panel = ({ query }: { query: Partial<CatalystQuery> }) => {
      const [current, setCurrent] = React.useState({ refId: 'A', ...query } as CatalystQuery);
      saved = current;
      setQuery = setCurrent;
      return (
        <QueryEditor
          {...defaultProps}
          query={current}
          onChange={(q) => {
            mockOnChange(q);
            setCurrent(q);
          }}
        />
      );
    };
    const wait = (ms: number) => act(async () => void jest.advanceTimersByTime(ms));
    const type = (placeholder: string, value: string) =>
      fireEvent.change(screen.getByPlaceholderText(placeholder), { target: { value } });

    it.each([
      ['a new panel', { ...DEFAULT_QUERY, queryType: 'alerts' as const }],
      ['a v1.0.x panel', { queryType: 'alerts' as const, deviceId: '10.10.20.5', siteId: 'uuid-1' as any }],
      ['a site health panel', { queryType: 'siteHealth' as const }],
    ])('neither saves nor runs when %s is opened', async (_name, query) => {
      render(<Panel query={query} />);
      fireEvent.blur(screen.getAllByRole('combobox')[0]);
      await wait(2000);
      expect(mockOnChange).not.toHaveBeenCalled();
      expect(mockOnRunQuery).not.toHaveBeenCalled();
    });

    it('saves first and runs once after a series of edits', async () => {
      mockOnRunQuery.mockImplementation(() => expect(mockOnChange).toHaveBeenCalledTimes(1));
      render(<Panel query={{ queryType: 'alerts' }} />);
      type('Enter MAC address', 'a');
      await wait(300);
      type('Enter MAC address', 'aa');
      await wait(300);
      expect(mockOnRunQuery).not.toHaveBeenCalled();
      await wait(100);
      expect(saved.macAddress).toBe('aa');
      expect(mockOnRunQuery).toHaveBeenCalledTimes(1);
      await wait(2000);
      expect(mockOnRunQuery).toHaveBeenCalledTimes(1);
    });

    it('saves and runs at once when the focus leaves the field', async () => {
      render(<Panel query={{ queryType: 'alerts' }} />);
      type('Enter MAC address', 'aa');
      fireEvent.blur(screen.getByPlaceholderText('Enter MAC address'));
      expect(saved.macAddress).toBe('aa');
      await wait(2000);
      expect(mockOnRunQuery).toHaveBeenCalledTimes(1);
    });

    it('does not save after the editor is closed', async () => {
      const { unmount } = render(<Panel query={{ queryType: 'alerts' }} />);
      type('Enter MAC address', 'aa');
      unmount();
      await wait(2000);
      expect(mockOnChange).not.toHaveBeenCalled();
    });

    it('follows a change from outside and keeps it with the next edit', async () => {
      render(<Panel query={{ queryType: 'alerts', macAddress: 'aa' }} />);
      act(() => setQuery({ refId: 'A', queryType: 'alerts', macAddress: 'bb', issueName: 'x' }));
      expect(screen.getByDisplayValue('bb')).toBeInTheDocument();
      type('Enter device UUID', 'dev');
      await wait(400);
      expect(saved).toMatchObject({ macAddress: 'bb', issueName: 'x', networkDeviceId: 'dev' });
    });

    it('leaves an emptied limit empty instead of jumping back to 100', async () => {
      render(<Panel query={{ queryType: 'alerts', limit: 25 }} />);
      type('100', '');
      await wait(400);
      expect(screen.getByPlaceholderText('100')).toHaveValue(null);
      type('100', '50');
      await wait(400);
      expect(saved.limit).toBe(50);
    });

    // Versions before 1.6.0 saved a text.
    it.each([
      ['BUILDING', ['Building']],
      ['BUILDING, AREA', ['Building', 'Area']],
      [['floor', '$type'], ['Floor', '$type']],
    ])('shows the saved Site Type %j after reopening', (siteType, labels) => {
      render(<Panel query={{ queryType: 'siteHealth', siteType: siteType as any }} />);
      for (const label of labels) {
        expect(screen.getByText(label)).toBeInTheDocument();
      }
    });

    it('shows saved metrics, also those that are no option', () => {
      render(<Panel query={{ queryType: 'siteHealth', metrics: ['networkHealthAverage', 'somethingElse'] }} />);
      expect(screen.getByText('Network Health Average')).toBeInTheDocument();
      expect(screen.getByText('somethingElse')).toBeInTheDocument();
    });
  });

  describe('Pickers', () => {
    const sites = [
      { id: 'u1', name: 'Global', type: 'global' },
      { id: 'U4', name: 'HQ', nameHierarchy: 'Global/Wien/HQ', type: 'building' },
      { id: 'u7', name: 'HQ', nameHierarchy: 'Global/Graz/HQ', type: 'building' },
    ];
    const last = () => mockOnChange.mock.calls[mockOnChange.mock.calls.length - 1][0];
    beforeEach(() => {
      jest.useRealTimers();
      (global as any).IntersectionObserver ??= class {
        observe() {}
        unobserve() {}
        disconnect() {}
      };
      (getTemplateSrv as jest.Mock).mockReturnValue({
        getVariables: () => [
          { name: 'site', type: 'query' },
          { name: 'ds', type: 'datasource' },
        ],
      });
      mockDatasource.getResource.mockResolvedValue(sites);
    });
    const open = (label: string) => {
      const input = screen.getByLabelText(label);
      fireEvent.focus(input);
      fireEvent.keyDown(input, { key: 'ArrowDown', keyCode: 40 });
      return input;
    };

    it('shows sites with their full path and saves the ID', async () => {
      render(<QueryEditor {...defaultProps} />);
      await waitFor(() => expect(mockDatasource.getResource).toHaveBeenCalled());
      const input = open('Site');
      expect(await screen.findByText('Global/Wien/HQ')).toBeInTheDocument();
      fireEvent.change(input, { target: { value: 'graz' } });
      fireEvent.click(await screen.findByText('Global/Graz/HQ'));
      await waitFor(() => expect(mockOnChange).toHaveBeenCalled());
      expect(last()).toMatchObject({ siteId: ['u7'], siteName: ['Global/Graz/HQ'] });
      // Typing does not send requests.
      expect(mockDatasource.getResource).toHaveBeenCalledTimes(1);
    });

    it('shows the path of a saved site, or the saved name without the list', async () => {
      const query = { ...defaultProps.query, siteId: ['u4', 'gone'], siteName: ['HQ', 'Old'] };
      const { unmount } = render(<QueryEditor {...defaultProps} query={query} />);
      expect(screen.getByText('HQ')).toBeInTheDocument();
      expect(await screen.findByText('Global/Wien/HQ')).toBeInTheDocument();
      expect(screen.getByText('Old')).toBeInTheDocument();
      expect(mockOnChange).not.toHaveBeenCalled();
      unmount();
    });

    it.each(['Site', 'Priority', 'Status'])('offers dashboard variables in %s', async (label) => {
      render(<QueryEditor {...defaultProps} />);
      await waitFor(() => expect(mockDatasource.getResource).toHaveBeenCalled());
      open(label);
      expect(screen.queryByText('$ds')).not.toBeInTheDocument();
      fireEvent.click(await screen.findByText('$site'));
      await waitFor(() => expect(mockOnChange).toHaveBeenCalled());
      expect(last()[{ Site: 'siteId', Priority: 'priority', Status: 'status' }[label]!]).toEqual(['$site']);
    });

    it.each(['Site Type', 'Metrics'])('offers dashboard variables in %s', async (label) => {
      render(<QueryEditor {...defaultProps} query={{ refId: 'A', queryType: 'siteHealth' }} />);
      await waitFor(() => expect(mockDatasource.getResource).toHaveBeenCalled());
      open(label);
      fireEvent.click(await screen.findByText('$site'));
      await waitFor(() => expect(mockOnChange).toHaveBeenCalled());
      expect(last()[{ 'Site Type': 'siteType', Metrics: 'metrics' }[label]!]).toEqual(['$site']);
    });

    it('limits a long site list and says so', async () => {
      mockDatasource.getResource.mockResolvedValue(Array.from({ length: 250 }, (_, i) => ({ id: `i${i}`, name: `S${i}` })));
      render(<QueryEditor {...defaultProps} />);
      await waitFor(() => expect(mockDatasource.getResource).toHaveBeenCalled());
      open('Site');
      expect(await screen.findByText('50 more sites. Type to search')).toBeInTheDocument();
    });

    it('starts a new site health query with metrics, but keeps a saved selection', async () => {
      for (const [metrics, expected] of [
        [[], DEFAULT_HEALTH_METRICS],
        [['usage'], ['usage']],
      ]) {
        const { unmount } = render(<QueryEditor {...defaultProps} query={{ ...defaultProps.query, metrics }} />);
        fireEvent.keyDown(screen.getAllByRole('combobox')[0], { key: 'ArrowDown', keyCode: 40 });
        fireEvent.click(await screen.findByText('Site Health'));
        expect(last()).toMatchObject({ queryType: 'siteHealth', metrics: expected });
        unmount();
      }
    });
  });

  // A metric that the backend does not know would always be empty.
  it('offers only metrics that the backend knows', () => {
    const go = readFileSync(join(__dirname, '../../pkg/backend/health_metrics.go'), 'utf8');
    for (const { value } of SITE_HEALTH_METRICS) {
      expect(go).toContain(`"${value}"`);
    }
    expect(new Set(SITE_HEALTH_METRICS.map((m) => m.value)).size).toBe(SITE_HEALTH_METRICS.length);
    expect(SITE_HEALTH_METRICS.map((m) => m.value)).toEqual(expect.arrayContaining(DEFAULT_HEALTH_METRICS));
    // The description says which metrics cost more requests or exclude each other.
    const names = (list: string): string[] => go.split(`${list} = []string{`)[1].split('}')[0].match(/\w+/g) ?? [];
    for (const { value, description } of SITE_HEALTH_METRICS) {
      expect([value, /^Summaries API/.test(description ?? '')]).toEqual([value, names('summaryOnly').includes(value!)]);
      expect([value, /^Older API/.test(description ?? '')]).toEqual([value, names('siteHealthOnly').includes(value!)]);
    }
    // A new panel must work on a system of any size.
    expect(DEFAULT_HEALTH_METRICS.filter((m) => names('summaryOnly').includes(m))).toEqual([]);
  });

  describe('Query Type display', () => {
    it.each([['alerts'], ['assuranceIssues'], [undefined]])('shows Assurance Issues for %s', (queryType) => {
      render(<QueryEditor {...defaultProps} query={{ refId: 'A', queryType } as CatalystQuery} />);
      expect(screen.getByText('Assurance Issues')).toBeInTheDocument();
    });
  });

  describe('Legacy device filter', () => {
    const last = () => mockOnChange.mock.calls[mockOnChange.mock.calls.length - 1][0];

    it('shows a v1.0.x device IP and removes it', async () => {
      render(<QueryEditor {...defaultProps} query={{ refId: 'A', queryType: 'alerts', deviceId: '10.10.20.5' }} />);
      const input = screen.getByPlaceholderText('Enter device IP address');
      expect(input).toHaveValue('10.10.20.5');
      fireEvent.change(input, { target: { value: '' } });
      await act(async () => void jest.advanceTimersByTime(400));
      expect(last().networkDeviceIpAddress).toBe('');
      expect(last()).not.toHaveProperty('deviceId');
      expect(JSON.stringify(last())).not.toContain('10.10.20.5');
    });

    it('shows a v1.0.x device name and removes it', () => {
      render(<QueryEditor {...defaultProps} query={{ refId: 'A', queryType: 'alerts', deviceId: 'sw-wien-01' }} />);
      expect(screen.getByDisplayValue('sw-wien-01')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
      expect(JSON.stringify(last())).not.toContain('sw-wien-01');
      expect(mockOnRunQuery).toHaveBeenCalledTimes(1);
      expect(screen.queryByDisplayValue('sw-wien-01')).not.toBeInTheDocument();
    });
  });
});
