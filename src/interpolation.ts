// interpolation.ts: dashboard variables in query fields.
import { getTemplateSrv } from '@grafana/runtime';
import type { ScopedVars, SelectableValue } from '@grafana/data';

// Marks the place of a variable. It cannot be in a field: inputs have no control characters.
const MARK = '\u0000';

/**
 * Replaces the variables in a list filter. A variable with several values, also "All",
 * becomes several entries. Without this, Grafana returns the single text {a,b}.
 * Entries that become empty are dropped, so an empty variable removes its filter.
 */
export function interpolateList(values: string[], scopedVars: ScopedVars): string[] {
  const out = new Set<string>();
  for (const text of values) {
    const lists: string[][] = [];
    const replaced =
      getTemplateSrv().replace(text, scopedVars, (value: unknown) => {
        lists.push((Array.isArray(value) ? value : [value]).map((v) => String(v ?? '')));
        return `${MARK}${lists.length - 1}${MARK}`;
      }) ?? '';
    // Every second piece is the number of a variable.
    let entries = [''];
    replaced.split(MARK).forEach((piece, i) => {
      const options = i % 2 === 1 ? lists[Number(piece)] : [piece];
      entries = entries.flatMap((entry) => options.map((option) => entry + option));
    });
    entries.map((entry) => entry.trim()).forEach((entry) => entry !== '' && out.add(entry));
  }
  return [...out];
}

// One variable, without a format such as ${site:csv}.
const VARIABLE = /^(\$\w+|\$\{\w+\}|\[\[\w+\]\])$/;

/**
 * Reports whether an entry is a variable with "All" selected and * as its custom "All" value.
 * Grafana inserts only the custom "All" value without calling the format function, so a typed *
 * and a normal value * of a variable are not meant.
 */
export function selectsAll(values: string[], scopedVars: ScopedVars): boolean {
  return values.some(
    (text) => VARIABLE.test(text.trim()) && getTemplateSrv().replace(text.trim(), scopedVars, () => '')?.trim() === '*'
  );
}

/** Splits the text of an input field with several values. */
export function splitText(text: string): string[] {
  return text
    .split(',')
    .map((v) => v.trim())
    .filter((v) => v !== '');
}

const WITHOUT_VALUES = ['adhoc', 'groupby', 'datasource', 'interval', 'system', 'snapshot'];

/** The dashboard variables as options for a picker. */
export function variableOptions(): Array<SelectableValue<string>> {
  const variables = getTemplateSrv()?.getVariables?.() ?? [];
  return variables
    .filter((v) => !WITHOUT_VALUES.includes(v.type))
    .map((v) => ({ label: `$${v.name}`, value: `$${v.name}`, description: 'Dashboard variable' }));
}
