// ConfigEditor: Grafana plugin configuration UI for Catalyst datasource.
// Allows users to set connection details, credentials, and security options.
// All logic is handled via controlled components and Grafana's plugin API.
import React, { ChangeEvent, useState } from 'react';
import type { DataSourcePluginOptionsEditorProps, SelectableValue } from '@grafana/data';
import { Alert, Field, Input, SecretInput, SecretTextArea, Switch, Select } from '@grafana/ui';
import type { CatalystJsonData, CatalystSecureJsonData } from '../types';
import { HelpTooltip } from './HelpTooltip';
import { DEFAULT_CACHE_SECONDS, hasUserinfo, isPlainHttp, MAX_CACHE_SECONDS, validateConfig } from '../validation';

// toNumber: value of a number input; an empty one removes the setting
const toNumber = (e: ChangeEvent<HTMLInputElement>) =>
  e.currentTarget.value.trim() === '' ? undefined : Number(e.currentTarget.value);

// firstError: message for the first problem of the config, or undefined if it is valid
const firstError = (config: CatalystJsonData) => validateConfig(config).errors[0];

// Props: Grafana passes plugin config and change handler
type Props = DataSourcePluginOptionsEditorProps<CatalystJsonData, CatalystSecureJsonData>;

// ConfigEditor main component
export const ConfigEditor: React.FC<Props> = ({ options, onOptionsChange }) => {
  // Destructure config objects for clarity
  const { jsonData, secureJsonData, secureJsonFields } = options;
  
  // State for validation errors. A new datasource starts without an error.
  const [validationError, setValidationError] = useState<string | undefined>(() =>
    jsonData?.baseUrl ? firstError(jsonData) : undefined
  );
  // A typed URL with credentials: shown to the user, but never put into jsonData.
  const [rejectedUrl, setRejectedUrl] = useState<string>();

  // setJson: Update non-secure config fields
  const setJson = (patch: Partial<CatalystJsonData>) => {
    const updated = { ...(jsonData ?? {}), ...patch };
    onOptionsChange({ ...options, jsonData: updated });
    
    // Validate on change
    setValidationError(firstError(rejectedUrl === undefined ? updated : { ...updated, baseUrl: rejectedUrl }));
  };

  // Endpoint options for selection (Grafana Select format)
  const endpointOptions: Array<SelectableValue<string>> = [
    { label: 'Issues/Alerts', value: 'alerts' },
    { label: 'Site Health', value: 'siteHealth' },
  ];

  // Handler: Update endpoint selection for Grafana Select
  const onEndpointChange = (v: SelectableValue<string>) => setJson({ endpoint: v.value });

  // setSecure: Update secure config fields (username, password, token)
  const setSecure = (patch: Partial<CatalystSecureJsonData>) =>
    onOptionsChange({ ...options, secureJsonData: { ...(secureJsonData ?? {}), ...patch } });

  // Handler: Update base URL field
  const onBaseUrl = (e: ChangeEvent<HTMLInputElement>) => {
    const baseUrl = e.currentTarget.value;
    const rejected = hasUserinfo(baseUrl);
    setRejectedUrl(rejected ? baseUrl : undefined);
    onOptionsChange({ ...options, jsonData: { ...(jsonData ?? {}), baseUrl: rejected ? '' : baseUrl } });
    setValidationError(firstError({ ...jsonData, baseUrl }));
  };
  // Handler: Update username field
  const onUser = (e: ChangeEvent<HTMLInputElement>) => setSecure({ username: e.currentTarget.value });

  // Handler: Reset username (marks as not configured)
  const onResetUser = () =>
    onOptionsChange({
      ...options,
      secureJsonFields: { ...(options.secureJsonFields ?? {}), username: false },
      secureJsonData: { ...(options.secureJsonData ?? {}), username: '' },
    });

  // Handler: Update password field
  const onPass = (e: ChangeEvent<HTMLInputElement>) => setSecure({ password: e.currentTarget.value });
  // Handler: Reset password (marks as not configured)
  const onResetPass = () =>
    onOptionsChange({
      ...options,
      secureJsonFields: { ...(options.secureJsonFields ?? {}), password: false },
      secureJsonData: { ...(options.secureJsonData ?? {}), password: '' },
    });

  // Handler: Update API token field
  const onToken = (e: ChangeEvent<HTMLInputElement>) => setSecure({ apiToken: e.currentTarget.value });
  // Handler: Reset API token (marks as not configured)
  const onResetToken = () =>
    onOptionsChange({
      ...options,
      secureJsonFields: { ...(options.secureJsonFields ?? {}), apiToken: false },
      secureJsonData: { ...(options.secureJsonData ?? {}), apiToken: '' },
    });

  // Handler: Reset CA certificate (marks as not configured)
  const onResetCACert = () =>
    onOptionsChange({
      ...options,
      secureJsonFields: { ...(options.secureJsonFields ?? {}), tlsCACert: false },
      secureJsonData: { ...(options.secureJsonData ?? {}), tlsCACert: '' },
    });

  const baseUrlText = rejectedUrl ?? jsonData?.baseUrl ?? '';
  const caCert = secureJsonData?.tlsCACert ?? '';
  const caCertInvalid = caCert.trim() !== '' && !caCert.includes('-----BEGIN CERTIFICATE-----');

  // Render: Form fields for all config options
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      {/* Display validation errors if any */}
      {validationError && (
        <Alert severity="error" title="Configuration Error">
          {validationError}
        </Alert>
      )}
      {jsonData?.allowInsecureHttp && isPlainHttp(baseUrlText) && (
        <Alert severity="warning" title="Connection is not encrypted">
          The username, password and token are sent in clear text over http://. Anyone on the network path can read them.
        </Alert>
      )}
      {jsonData?.insecureSkipVerify && (
        <Alert severity="warning" title="TLS certificate is not verified">
          Anyone on the network path can pose as Catalyst Center and read the credentials. For an appliance with a
          private CA, use &quot;Verify with CA certificate&quot; instead.
        </Alert>
      )}

      {/* Endpoint selection dropdown (Grafana Select) */}
      <Field
        label={
          <span>
            Default query type
            <HelpTooltip content="Query type of new panels. It does not change saved queries, and each query can use another type." />
          </span>
        }
        description="Query type of new panels"
      >
        <Select
          options={endpointOptions}
          value={endpointOptions.find((opt) => opt.value === (jsonData?.endpoint ?? 'alerts'))}
          onChange={onEndpointChange}
          width={30}
        />
      </Field>

      {/* Catalyst Base URL field. A path is the prefix of a reverse proxy (ADR-0014). */}
      <Field
        label={
          <span>
            Catalyst Base URL
            <HelpTooltip
              content="The base URL of your Cisco Catalyst Center instance. Include any proxy prefixes. Example: https://catalyst.example.com"
              link="https://github.com/kljama/grafana-catalyst-datasource/blob/main/src/README.md#configuration"
            />
          </span>
        }
        description="https://<host>, or https://<gateway>/<path> if a reverse proxy serves Catalyst Center below a path. A part from /dna on is ignored."
        invalid={validationError?.includes('Base URL')}
        error={validationError?.includes('not a valid URL') ? 'Invalid Base URL format' : undefined}
      >
        <Input
          value={baseUrlText}
          onChange={onBaseUrl}
          placeholder="https://catalyst.example.com"
          width={60}
          invalid={validationError?.includes('Base URL')}
        />
      </Field>

      {/* Opt-in for http:// (ADR-0003) */}
      <Field
        label="Allow unencrypted HTTP"
        description="Needed for an http:// base URL. Credentials are then sent in clear text."
      >
        <Switch
          value={!!jsonData?.allowInsecureHttp}
          onChange={(e) => setJson({ allowInsecureHttp: e.currentTarget.checked })}
        />
      </Field>

      {/* Verified TLS with a private CA (ADR-0005) */}
      <Field
        label="Verify with CA certificate"
        description="For an appliance whose certificate comes from a private CA or is self-signed."
      >
        <Switch
          value={!!jsonData?.tlsAuthWithCACert}
          onChange={(e) => setJson({ tlsAuthWithCACert: e.currentTarget.checked })}
        />
      </Field>
      {jsonData?.tlsAuthWithCACert && (
        <>
          <Field
            label="CA certificate"
            description="One or more certificates in PEM format. A Catalyst Center with its factory certificate also needs the TLS server name below, otherwise the connection fails with a host name mismatch."
            invalid={caCertInvalid}
            error={caCertInvalid ? 'Must begin with -----BEGIN CERTIFICATE-----' : undefined}
          >
            <SecretTextArea
              isConfigured={!!secureJsonFields?.tlsCACert}
              value={caCert}
              onChange={(e) => setSecure({ tlsCACert: e.currentTarget.value })}
              onReset={onResetCACert}
              placeholder="-----BEGIN CERTIFICATE-----"
              rows={6}
              cols={60}
            />
          </Field>
          {/* The Grafana SDK reads serverName only together with tlsAuthWithCACert. */}
          <Field
            label="TLS server name"
            description="Name in the server certificate, if it differs from the host in the base URL. The usual factory default is dragonfly-kong-frontend; verifying that certificate needs both this name and the CA certificate."
          >
            <Input
              value={jsonData?.serverName ?? ''}
              onChange={(e) => setJson({ serverName: e.currentTarget.value })}
              placeholder="catalyst.internal"
              width={40}
            />
          </Field>
        </>
      )}

      {/* TLS verification toggle */}
      <Field
        label={
          <span>
            Skip TLS verification
            <HelpTooltip content="Only enable this for development/lab environments with self-signed certificates. Not recommended for production." />
          </span>
        }
        description="Disable TLS certificate verification (use with caution)"
      >
        <Switch
          value={!!jsonData?.insecureSkipVerify}
          onChange={(e) => setJson({ insecureSkipVerify: e.currentTarget.checked })}
        />
      </Field>

      {/* Username field (secure) */}
      <Field
        label={
          <span>
            Username
            <HelpTooltip content="Username for Catalyst Center API authentication. Used to obtain an X-Auth-Token." />
          </span>
        }
        description="Username for API authentication"
      >
        {/* SecretInput hides what is typed, which only makes sense for a stored value. */}
        {secureJsonFields?.username ? (
          <SecretInput isConfigured onReset={onResetUser} placeholder="dnac-api-user" width={40} />
        ) : (
          <Input value={secureJsonData?.username ?? ''} onChange={onUser} placeholder="dnac-api-user" width={40} />
        )}
      </Field>

      {/* Password field (secure, resettable) */}
      <Field
        label={
          <span>
            Password
            <HelpTooltip content="Password for Catalyst Center API authentication. Stored securely by Grafana." />
          </span>
        }
        description="Password for API authentication"
      >
        <SecretInput
          isConfigured={!!secureJsonFields?.password}
          value={secureJsonData?.password}
          onChange={onPass}
          onReset={onResetPass}
          placeholder="••••••••"
          width={40}
        />
      </Field>

      {/* API Token field (secure, optional, overrides password) */}
      <Field
        label={
          <span>
            API Token (override)
            <HelpTooltip content="Optional pre-issued X-Auth-Token. If provided, bypasses username/password authentication. Leave empty to use username/password." />
          </span>
        }
        description="Optional: paste a pre-issued X-Auth-Token to bypass username/password"
      >
        <SecretInput
          isConfigured={!!secureJsonFields?.apiToken}
          value={secureJsonData?.apiToken}
          onChange={onToken}
          onReset={onResetToken}
          placeholder="(optional) Paste X-Auth-Token"
          width={40}
        />
      </Field>

      {/* Shared results (ADR-0019) */}
      <Field
        label="Share results for"
        description="Panels and viewers with the same query share a result for this time. 0: every panel asks Catalyst Center. Alert rules do not use it."
        invalid={validationError?.includes('Share results for')}
      >
        <Input
          id="catalyst-cache-seconds"
          type="number"
          min={0}
          max={MAX_CACHE_SECONDS}
          value={jsonData?.cacheSeconds ?? ''}
          onChange={(e: ChangeEvent<HTMLInputElement>) => setJson({ cacheSeconds: toNumber(e) })}
          placeholder={String(DEFAULT_CACHE_SECONDS)}
          suffix="seconds"
          width={20}
        />
      </Field>
    </div>
  );
};
