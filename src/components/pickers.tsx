// Pickers of the query editor.
import React, { useRef, useState } from 'react';
import { AsyncSelect, MultiSelect } from '@grafana/ui';
import type { SelectableValue } from '@grafana/data';
import type { DataSource } from '../datasource';
import type { CatalystSite } from '../types';
import { variableOptions } from '../interpolation';

// Options shown at once. A menu with thousands of entries blocks the browser.
const MAX_SITE_OPTIONS = 200;

/** Full path of a site. Two sites can have the same name. */
export const sitePath = (site: CatalystSite) => site.nameHierarchy || site.name;

type SitePickerProps = {
  datasource: DataSource;
  siteId?: string[];
  /** Saved labels, used until the site list is loaded. */
  siteName?: string[];
  onChange: (siteId: string[], siteName: string[]) => void;
};

export const SitePicker: React.FC<SitePickerProps> = ({ datasource, siteId = [], siteName = [], onChange }) => {
  const [paths, setPaths] = useState<Record<string, string>>({});
  const request = useRef<Promise<CatalystSite[]>>();

  // One request per editor, not one per typed character. A failure is tried again.
  const loadSites = () => {
    request.current ??= (async () => {
      try {
        // No Grafana error popup: a failure is shown inside the picker (see catch).
        const sites: CatalystSite[] = await datasource.getResource('sites', undefined, { showErrorAlert: false });
        setPaths(Object.fromEntries(sites.map((s) => [s.id.toLowerCase(), sitePath(s)])));
        return sites;
      } catch (error) {
        request.current = undefined;
        throw error;
      }
    })();
    return request.current;
  };

  const loadOptions = async (input: string): Promise<Array<SelectableValue<string>>> => {
    const text = input.toLowerCase();
    const matches = (o: SelectableValue<string>) => !text || o.label!.toLowerCase().includes(text);
    const variables = variableOptions().filter(matches);
    try {
      const sites = (await loadSites())
        .map((s) => ({ label: sitePath(s), value: s.id, description: s.type }))
        .filter(matches)
        .sort((a, b) => a.label.localeCompare(b.label));
      const more = sites.length - MAX_SITE_OPTIONS;
      return [
        ...variables,
        ...sites.slice(0, MAX_SITE_OPTIONS),
        ...(more > 0 ? [{ label: `${more} more sites. Type to search`, value: '', isDisabled: true }] : []),
      ];
    } catch (error) {
      console.error('Failed to load site options', error);
      // Show the reason in the picker instead of an empty "No options found".
      const err = error as { data?: { message?: string }; message?: string };
      const reason = err?.data?.message ?? err?.message ?? String(error);
      return [...variables, { label: `Could not load sites: ${reason}`, value: '', isDisabled: true }];
    }
  };

  return (
    <AsyncSelect<string>
      isMulti
      aria-label="Site"
      width={40}
      loadOptions={loadOptions}
      defaultOptions
      allowCustomValue
      value={siteId.map((id, i) => ({ label: paths[id.toLowerCase()] ?? (siteName[i] || id), value: id }))}
      onChange={(v) => {
        const items = v as unknown as Array<SelectableValue<string>>; // isMulti
        onChange(
          items.map((item) => item.value!),
          items.map((item) => item.label ?? item.value!)
        );
      }}
      isClearable
      placeholder="All sites"
    />
  );
};

type ListPickerProps = {
  label: string;
  options: Array<SelectableValue<string>>;
  value?: string[];
  onChange: (value: string[]) => void;
  placeholder?: string;
};

/** Multi-select with dashboard variables. Saved values that are no option stay visible. */
export const ListPicker: React.FC<ListPickerProps> = ({ label, options, value = [], onChange, placeholder }) => (
  <MultiSelect
    aria-label={label}
    width={40}
    options={[...variableOptions(), ...options]}
    value={value.map((v) => options.find((o) => o.value === v) ?? { label: v, value: v })}
    onChange={(v) => onChange(v.map((item) => item.value!))}
    allowCustomValue
    placeholder={placeholder}
  />
);
