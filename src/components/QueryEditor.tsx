import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Button, Field, Input, InlineField, MultiSelect, Switch, AsyncSelect, Select } from '@grafana/ui';
import type { QueryEditorProps, SelectableValue } from '@grafana/data';
import { DataSource } from '../datasource';
import {
  CatalystQuery,
  CatalystJsonData,
  CatalystPriority,
  CatalystIssueStatus,
  DEFAULT_ISSUE_LIMIT,
  MAX_ISSUE_LIMIT,
  QueryType,
} from '../types';
import { migrateQuery } from '../migrations';

// Props: Provided by Grafana plugin system
type Props = QueryEditorProps<DataSource, CatalystQuery, CatalystJsonData>;

// Delay between the last edit and saving plus running the query
const COMMIT_DELAY_MS = 400;

/**
 * useQueryDraft: edits show at once and are saved and run together after a pause,
 * or when the focus leaves a field. Without an edit nothing is saved or run, so
 * opening a panel neither marks it as changed nor sends a request.
 */
function useQueryDraft({ query, onChange, onRunQuery }: Pick<Props, 'query' | 'onChange' | 'onRunQuery'>) {
  const [draft, setDraft] = useState<Partial<CatalystQuery>>({});
  const draftRef = useRef(draft);
  const timer = useRef<ReturnType<typeof setTimeout>>();
  // The timer must see the props of its own time, not those of the edit.
  const props = useRef({ query, onChange, onRunQuery });
  props.current = { query, onChange, onRunQuery };

  const replaceDraft = (next: Partial<CatalystQuery>) => {
    draftRef.current = next;
    setDraft(next);
  };

  /** Saves and runs pending edits now. Does nothing without an edit. */
  const flush = () => {
    if (timer.current === undefined) {
      return;
    }
    clearTimeout(timer.current);
    timer.current = undefined;
    props.current.onChange({ ...migrateQuery(props.current.query), ...draftRef.current });
    props.current.onRunQuery();
  };

  const update = (patch: Partial<CatalystQuery>) => {
    replaceDraft({ ...draftRef.current, ...patch });
    clearTimeout(timer.current);
    timer.current = setTimeout(flush, COMMIT_DELAY_MS);
  };

  // The saved edit came back (or the query changed elsewhere): the draft is done.
  useEffect(() => {
    if (timer.current === undefined && Object.keys(draftRef.current).length > 0) {
      replaceDraft({});
    }
  }, [query]);

  useEffect(() => () => clearTimeout(timer.current), []);

  const saved = useMemo(() => migrateQuery(query), [query]);
  return { filters: { ...saved, ...draft }, update, flush };
}

// Priority dropdown options
const PRIORITY_OPTIONS: Array<SelectableValue<CatalystPriority>> = [
  { label: 'P1', value: 'P1' },
  { label: 'P2', value: 'P2' },
  { label: 'P3', value: 'P3' },
  { label: 'P4', value: 'P4' },
];

// Issue status dropdown options
const STATUS_OPTIONS: Array<SelectableValue<CatalystIssueStatus>> = [
  { label: 'ACTIVE', value: 'ACTIVE' },
  { label: 'RESOLVED', value: 'RESOLVED' },
  { label: 'IGNORED', value: 'IGNORED' },
];

const siteHealthMetricOptions: Array<SelectableValue<string>> = [
  { label: 'Client Count (Total)', value: 'clientCount' },
  { label: 'Total Clients (numberOfClients)', value: 'numberOfClients' },
  { label: 'Connected Wired Clients (numberOfWiredClients)', value: 'numberOfWiredClients' },
  { label: 'Total Connected Wired Clients', value: 'totalNumberOfConnectedWiredClients' },
  { label: 'Active Wireless Clients (numberOfWirelessClients)', value: 'numberOfWirelessClients' },
  { label: 'Total Active Wireless Clients', value: 'totalNumberOfActiveWirelessClients' },
  { label: 'Wired Clients (Good)', value: 'wiredGoodClients' },
  { label: 'Wireless Clients (Good)', value: 'wirelessGoodClients' },
  { label: 'Healthy Network Device %', value: 'healthyNetworkDevicePercentage' },
  { label: 'Healthy Clients %', value: 'healthyClientsPercentage' },
  { label: 'Wired Client Health', value: 'clientHealthWired' },
  { label: 'Wireless Client Health', value: 'clientHealthWireless' },
  { label: 'Number of Network Devices', value: 'numberOfNetworkDevice' },
  { label: 'Network Health Average', value: 'networkHealthAverage' },
  { label: 'Network Health (Access)', value: 'networkHealthAccess' },
  { label: 'Network Health (Core)', value: 'networkHealthCore' },
  { label: 'Network Health (AP)', value: 'networkHealthAP' },
  { label: 'Network Health (WLC)', value: 'networkHealthWLC' },
  { label: 'Network Health (Switch)', value: 'networkHealthSwitch' },
  { label: 'Access Devices (Total)', value: 'accessTotalCount' },
  { label: 'Access Devices (Good)', value: 'accessGoodCount' },
  { label: 'AP Devices (Good)', value: 'apDeviceGoodCount' },
  { label: 'AP Devices (Total)', value: 'apDeviceTotalCount' },
  { label: 'Switch Devices (Good)', value: 'switchDeviceGoodCount' },
  { label: 'Switch Devices (Total)', value: 'switchDeviceTotalCount' },
];

const queryTypeOptions: Array<SelectableValue<QueryType>> = [
  { label: 'Assurance Issues', value: 'assuranceIssues' },
  { label: 'Site Health', value: 'siteHealth' },
];

/** An empty or invalid limit is left out; the default then applies. */
function parseLimit(text: string): number | undefined {
  const n = parseInt(text, 10);
  return Number.isNaN(n) ? undefined : n;
}

const QueryEditor: React.FC<Props> = ({ query, onChange, onRunQuery, datasource }) => {
  // Saved queries of older versions (v1.0.x) are migrated first, so list fields
  // are always arrays (see migrations.ts).
  const { filters, update, flush } = useQueryDraft({ query, onChange, onRunQuery });
  // 'alerts' (v1.0.x and the default of new panels) is the old name of assuranceIssues.
  const queryType: QueryType = filters.queryType === 'siteHealth' ? 'siteHealth' : 'assuranceIssues';

  const loadSiteOptions = async (inputValue: string) => {
    try {
      // No Grafana error popup: a failure is shown inside the picker (see catch).
      const sites = await datasource.getResource('sites', undefined, { showErrorAlert: false });
      const siteOptions = sites.map((site: { name: string; id: string }) => ({
        label: site.name,
        value: site.id,
      }));

      if (!inputValue) {
        return siteOptions;
      }

      const filteredSites = siteOptions.filter((option: SelectableValue<string>) =>
        option.label!.toLowerCase().includes(inputValue.toLowerCase())
      );

      return filteredSites;
    } catch (error) {
      console.error('Failed to load site options', error);
      // Show the reason in the picker instead of an empty "No options found".
      const err = error as { data?: { message?: string }; message?: string };
      const reason = err?.data?.message ?? err?.message ?? String(error);
      return [{ label: `Could not load sites: ${reason}`, value: '', isDisabled: true }];
    }
  };

  // Render common and endpoint-specific filters
  return (
    <div className="gf-form-group" onBlur={flush}>
      <InlineField label="Query Type" labelWidth={14}>
        <Select
          width={40}
          options={queryTypeOptions}
          value={queryType}
          onChange={(v: SelectableValue<QueryType>) => {
            update({ queryType: v.value! });
            flush();
          }}
        />
      </InlineField>

      {queryType === 'siteHealth' ? (
        <>
          <InlineField label="Site Type" labelWidth={14}>
            <Input
              width={40}
              value={filters.siteType ?? ''}
              onChange={(e) => update({ siteType: e.currentTarget.value })}
              placeholder="e.g., BUILDING, AREA"
            />
          </InlineField>
          <InlineField label="Parent Site" labelWidth={14}>
            <Input
              width={40}
              value={filters.parentSiteName ?? ''}
              onChange={(e) => update({ parentSiteName: e.currentTarget.value })}
              placeholder="Filter by parent site name"
            />
          </InlineField>
          <InlineField label="Site" labelWidth={14}>
            <AsyncSelect
              isMulti
              width={40}
              loadOptions={loadSiteOptions}
              defaultOptions
              value={(filters.siteId ?? []).map((id, index) => ({ label: filters.siteName?.[index] || id, value: id }))}
              onChange={(v) => {
                const siteIds = v.map((item: SelectableValue<string>) => item.value!);
                const siteNames = v.map((item: SelectableValue<string>) => item.label!);
                update({ siteId: siteIds, siteName: siteNames });
              }}
              isClearable
              placeholder="Select a site"
            />
          </InlineField>
          <Field label="Metrics">
            <MultiSelect
              options={siteHealthMetricOptions}
              value={filters.metrics}
              onChange={(v) => update({ metrics: v.map((item) => item.value!) })}
            />
          </Field>
        </>
      ) : (
        <>
          <InlineField label="Site" labelWidth={14} tooltip="Includes all sites below the selected site. Global shows all issues.">
            <AsyncSelect
              isMulti
              width={40}
              loadOptions={loadSiteOptions}
              defaultOptions
              value={(filters.siteId ?? []).map((id, index) => ({ label: filters.siteName?.[index] || id, value: id }))}
              onChange={(v) => {
                const siteIds = v.map((item: SelectableValue<string>) => item.value!);
                const siteNames = v.map((item: SelectableValue<string>) => item.label!);
                update({ siteId: siteIds, siteName: siteNames });
              }}
              isClearable
              placeholder="Select sites to filter"
            />
          </InlineField>
          <InlineField label="Device ID" labelWidth={14}>
            <Input
              width={40}
              value={filters.networkDeviceId ?? ''}
              onChange={(e) => update({ networkDeviceId: e.currentTarget.value })}
              placeholder="Enter device UUID"
            />
          </InlineField>
          <InlineField label="Device IP" labelWidth={14}>
            <Input
              width={40}
              value={filters.networkDeviceIpAddress ?? ''}
              onChange={(e) => update({ networkDeviceIpAddress: e.currentTarget.value })}
              placeholder="Enter device IP address"
            />
          </InlineField>
          {filters.deviceId && (
            <InlineField
              label="Old device"
              labelWidth={14}
              tooltip="Saved by an older plugin version. It is neither a device UUID nor an IP address, so it does not filter. Use Device ID or Device IP instead."
            >
              <Input
                width={40}
                value={filters.deviceId}
                readOnly
                addonAfter={
                  <Button
                    variant="secondary"
                    onClick={() => {
                      update({ deviceId: undefined });
                      flush();
                    }}
                  >
                    Remove
                  </Button>
                }
              />
            </InlineField>
          )}
          <InlineField label="MAC Address" labelWidth={14}>
            <Input
              width={40}
              value={filters.macAddress ?? ''}
              onChange={(e) => update({ macAddress: e.currentTarget.value })}
              placeholder="Enter MAC address"
            />
          </InlineField>
          <Field label="Priority">
            <MultiSelect
              options={PRIORITY_OPTIONS}
              value={filters.priority}
              onChange={(v) => update({ priority: v.map((item) => item.value!) })}
            />
          </Field>
          <Field label="Status">
            <MultiSelect
              options={STATUS_OPTIONS}
              value={filters.status}
              onChange={(v) => update({ status: v.map((item) => item.value!) })}
            />
          </Field>
          <InlineField label="Limit" labelWidth={14}>
            <Input
              width={20}
              type="number"
              min={1}
              max={MAX_ISSUE_LIMIT}
              value={filters.limit ?? ''}
              onChange={(e) => update({ limit: parseLimit(e.currentTarget.value) })}
              placeholder={String(DEFAULT_ISSUE_LIMIT)}
            />
          </InlineField>
          <Field label="AI-Driven" description="If enabled, only returns issues identified by the AI engine.">
            <Switch
              value={filters.aiDriven === true}
              onChange={(e) => update({ aiDriven: e.currentTarget.checked })}
            />
          </Field>
          <Field label="Global Issues Only" description="If enabled, only returns issues that impact multiple sites or devices.">
            <Switch
              value={!!filters.isGlobal}
              onChange={(e) => update({ isGlobal: e.currentTarget.checked })}
            />
          </Field>
        </>
      )}
    </div>
  );
};

export default QueryEditor;
