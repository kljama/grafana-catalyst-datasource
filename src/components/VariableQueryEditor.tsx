// VariableQueryEditor: UI for configuring template variable queries in Grafana.
// Lets users select query type (priorities, statuses, sites, devices, MACs) and optional search.
// Generates query definition for display and backend use.
import React, { useEffect, useState } from 'react';
import { Field, Input, Select } from '@grafana/ui';
import type { SelectableValue } from '@grafana/data';
import type { CatalystVariableQuery } from '../types';
import { buildVariableQuery, definitionFor, parseVariableQuery } from '../variableQuery';

// Props: saved query (object, or text such as "priorities()") and change handler from Grafana
type VarQEProps = {
  query: CatalystVariableQuery | string | undefined;
  onChange: (query: CatalystVariableQuery, definition?: string) => void;
};

// QType: Supported variable query types
type QType = CatalystVariableQuery['type'];

// Dropdown options for variable query types
const TYPE_OPTIONS: Array<SelectableValue<QType>> = [
  { label: 'Priorities (P1..P4)', value: 'priorities' },
  { label: 'Issue Statuses', value: 'issueStatuses' },
  { label: 'Sites', value: 'sites' },
  { label: 'Devices', value: 'devices' },
  { label: 'MACs', value: 'macs' },
];

const HELP: Partial<Record<QType, string>> = {
  sites: 'All sites. The text is the full path, the value is the site ID for the filter Site.',
  devices: 'IDs of network devices with recent issues, for the filter Device ID. From the newest 125 issues.',
  macs: 'MAC addresses of clients and access points with recent issues. From the newest 125 issues.',
};

// VariableQueryEditor main component
const VariableQueryEditor: React.FC<VarQEProps> = ({ query, onChange }) => {
  const parsed = parseVariableQuery(query);
  const type: QType = parsed?.type ?? 'priorities';
  const search = parsed && 'search' in parsed ? (parsed.search ?? '') : '';
  const definition = definitionFor(buildVariableQuery(type, search));

  // The saved search is trimmed. Keep the typed text, or a space could never be entered.
  const [typed, setTyped] = useState(search);
  const searchText = typed.trim() === search ? typed : search;

  const update = (t: QType, s: string) => {
    const q = buildVariableQuery(t, s);
    onChange(q, definitionFor(q));
  };

  // Grafana does not run a variable with an empty query. Save the type that a new
  // variable shows, so its values appear without picking the same type again.
  useEffect(() => {
    if (!query) {
      update(type, search);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, for a new variable
  }, []);

  // Render: Variable query configuration form
  return (
    <div className="gf-form-group">
      {/* Query type dropdown */}
      <Field label="Type" description={HELP[type]}>
        <Select
          options={TYPE_OPTIONS}
          value={TYPE_OPTIONS.find((o) => o.value === type) ?? TYPE_OPTIONS[0]}
          onChange={(v) => update(v?.value ?? 'priorities', search)}
        />
      </Field>

      {/* Search field for types that support it */}
      {type !== 'priorities' && type !== 'issueStatuses' && (
        <Field label="Search (optional)">
          <Input
            value={searchText}
            onChange={(e) => {
              setTyped(e.currentTarget.value);
              update(type, e.currentTarget.value);
            }}
            placeholder="e.g. branch-a, 00:11:22  (optional; supports variables)"
          />
        </Field>
      )}

      {/* Query definition display */}
      <Field label="Definition">
        <Input value={definition} readOnly />
      </Field>
    </div>
  );
};

// Default export for plugin registration
export default VariableQueryEditor;
