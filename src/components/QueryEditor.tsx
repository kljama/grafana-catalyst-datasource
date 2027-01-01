import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Button, Input, InlineField, RadioButtonGroup, Select } from '@grafana/ui';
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
import { DEFAULT_HEALTH_METRICS, SITE_HEALTH_METRICS } from '../healthMetrics';
import { ListPicker, SitePicker } from './pickers';

// Props: Provided by Grafana plugin system
type Props = QueryEditorProps<DataSource, CatalystQuery, CatalystJsonData>;

// Delay between the last edit and saving plus running the query
const COMMIT_DELAY_MS = 400;

const LABEL_WIDTH = 16;
const SEVERAL = 'Separate several values with commas.';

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

const SITE_TYPE_OPTIONS: Array<SelectableValue<string>> = [
  { label: 'Area', value: 'area' },
  { label: 'Building', value: 'building' },
  { label: 'Floor', value: 'floor' },
];

// A filter that can also ask for "no". The text 'false' differs from false, which older
// versions saved for "no filter".
type Tristate = 'any' | 'yes' | 'no';
const TRISTATE_OPTIONS: Array<SelectableValue<Tristate>> = [
  { label: 'Any', value: 'any' },
  { label: 'Yes', value: 'yes' },
  { label: 'No', value: 'no' },
];
const toTristate = (v: boolean | 'false' | undefined): Tristate => (v === 'false' ? 'no' : v ? 'yes' : 'any');
const fromTristate = (v: Tristate): boolean | 'false' => (v === 'no' ? 'false' : v === 'yes');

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

  const sitePicker = (tooltip: string) => (
    <InlineField label="Site" labelWidth={LABEL_WIDTH} tooltip={tooltip}>
      <SitePicker
        datasource={datasource}
        siteId={filters.siteId}
        siteName={filters.siteName}
        onChange={(siteId, siteName) => update({ siteId, siteName })}
      />
    </InlineField>
  );
  const textInput = (
    label: string,
    key: 'networkDeviceId' | 'networkDeviceIpAddress' | 'macAddress' | 'issueName' | 'parentSiteName',
    placeholder: string,
    tooltip?: string
  ) => (
    <InlineField label={label} labelWidth={LABEL_WIDTH} tooltip={tooltip}>
      <Input
        width={40}
        value={filters[key] ?? ''}
        onChange={(e) => update({ [key]: e.currentTarget.value })}
        placeholder={placeholder}
      />
    </InlineField>
  );

  // Render common and endpoint-specific filters
  return (
    <div className="gf-form-group" onBlur={flush}>
      <InlineField label="Query Type" labelWidth={LABEL_WIDTH}>
        <Select
          width={40}
          options={queryTypeOptions}
          value={queryType}
          onChange={(v: SelectableValue<QueryType>) => {
            // No metrics means all of the older API, for saved queries. A new one starts
            // with a useful selection.
            const metrics = v.value === 'siteHealth' && !filters.metrics?.length ? DEFAULT_HEALTH_METRICS : filters.metrics;
            update({ queryType: v.value!, metrics });
            flush();
          }}
        />
      </InlineField>

      {queryType === 'siteHealth' ? (
        <>
          <InlineField
            label="Site Type"
            labelWidth={LABEL_WIDTH}
            tooltip="Without a type: areas and buildings. An area includes the devices of its buildings, so select one type before you add up values. Floors come from the site health summaries API."
          >
            <ListPicker
              label="Site Type"
              options={SITE_TYPE_OPTIONS}
              value={filters.siteType}
              onChange={(siteType) => update({ siteType })}
              placeholder="Area and building"
            />
          </InlineField>
          {sitePicker(
            'Shows the selected site and the sites directly below it. With a metric of the site health summaries API, for example Issues, it shows all sites below, and Global shows all sites.'
          )}
          {textInput('Parent Site', 'parentSiteName', 'Filter by parent site name', 'Shows only the sites directly below this one.')}
          <InlineField
            label="Metrics"
            labelWidth={LABEL_WIDTH}
            tooltip="Each metric is a column. Without a selection, the table has all columns of the older site health API. Metrics marked with Summaries API switch the whole query to that API: one request per 20 sites instead of 50, at most 800 sites, and an error if it fails."
          >
            <ListPicker
              label="Metrics"
              options={SITE_HEALTH_METRICS}
              value={filters.metrics}
              onChange={(metrics) => update({ metrics })}
              placeholder="All metrics of the older API"
            />
          </InlineField>
        </>
      ) : (
        <>
          {sitePicker('Includes all sites below the selected site. Global shows all issues.')}
          {textInput('Device ID', 'networkDeviceId', 'Enter device UUID', SEVERAL)}
          {textInput('Device IP', 'networkDeviceIpAddress', 'Enter device IP address', SEVERAL)}
          {filters.deviceId && (
            <InlineField
              label="Old device"
              labelWidth={LABEL_WIDTH}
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
          {textInput('MAC Address', 'macAddress', 'Enter MAC address', SEVERAL)}
          {textInput(
            'Issue Type',
            'issueName',
            'e.g. switch_cpu_high',
            `Internal name of the issue, as in the column Issue Type. ${SEVERAL}`
          )}
          <InlineField label="Priority" labelWidth={LABEL_WIDTH}>
            <ListPicker
              label="Priority"
              options={PRIORITY_OPTIONS}
              value={filters.priority}
              onChange={(priority) => update({ priority })}
              placeholder="All priorities"
            />
          </InlineField>
          <InlineField label="Status" labelWidth={LABEL_WIDTH}>
            <ListPicker
              label="Status"
              options={STATUS_OPTIONS}
              value={filters.status}
              onChange={(status) => update({ status })}
              placeholder="All statuses"
            />
          </InlineField>
          <InlineField
            label="Limit"
            labelWidth={LABEL_WIDTH}
            tooltip="One request per 25 issues. Catalyst Center 3.1.6 accepts 50 requests for issues per minute from one Grafana server, so a limit of 1000 (40 requests) uses most of them."
          >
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
          <InlineField label="AI-Driven" labelWidth={LABEL_WIDTH} tooltip="Issues that the AI engine of Catalyst Center found.">
            <RadioButtonGroup
              options={TRISTATE_OPTIONS}
              value={toTristate(filters.aiDriven)}
              onChange={(v) => update({ aiDriven: fromTristate(v) })}
            />
          </InlineField>
          <InlineField
            label="Global Issues"
            labelWidth={LABEL_WIDTH}
            tooltip="Yes: only issues that affect many devices or sites. The effect of No is unclear: some documents of Cisco say that it shows only the other issues, some say that it shows all."
          >
            <RadioButtonGroup
              options={TRISTATE_OPTIONS}
              value={toTristate(filters.isGlobal)}
              onChange={(v) => update({ isGlobal: fromTristate(v) })}
            />
          </InlineField>
        </>
      )}
    </div>
  );
};

export default QueryEditor;
