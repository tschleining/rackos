import {
  useState,
  type FormEvent,
} from "react";

import {
  isConnectorConfig,
  isConnectorCredentialRequest,

  type ConnectorConfig,
  type ConnectorConfiguration,
  type ConnectorUpdateRequest,
  type ConnectorCredentialRequest,
  type ConnectorTrustMode,
} from "@rackos/api-client";

import {
  StatusNotice,
} from "../../components/StatusNotice";

export type ConnectorFormMode =
  | "create"
  | "edit"
  | "credentials";

export type ConnectorFormSubmission =
  | {
      mode: "create";
      config: ConnectorConfig;
    }
  | {
      mode: "edit";
      request: ConnectorUpdateRequest;
    }
  | {
      mode: "credentials";
      request: ConnectorCredentialRequest;
    };

interface ConnectorFormProps {
  mode: ConnectorFormMode;
  initial: ConnectorConfiguration | null;
  blocked: boolean;

  onSave(
    submission: ConnectorFormSubmission,
  ): void;

  onCancel(): void;
}

const inputClass =
  "mt-2 min-h-11 w-full rounded-lg border border-rack-border bg-rack-background px-3 py-2 text-sm text-rack-primary disabled:opacity-50";

const buttonClass =
  "rounded-lg bg-rack-accent px-4 py-2.5 text-sm font-semibold text-rack-background disabled:opacity-50";

export function ConnectorForm({
  mode,
  initial,
  blocked,
  onSave,
  onCancel,
}: ConnectorFormProps) {
  const [revision] = useState(
    initial?.revision ?? null,
  );

  const [draft, setDraft] = useState({
    name: initial?.name ?? "",
    address: initial?.address ?? "",
    port: String(initial?.port ?? 8006),
    server_name: initial?.server_name ?? "",
    interval_seconds: String(
      initial?.interval_seconds ?? 60,
    ),
    timeout_seconds: String(
      initial?.timeout_seconds ?? 15,
    ),
  });

  const [trustMode, setTrustMode] =
    useState<ConnectorTrustMode>("system");

  const [error, setError] =
    useState<string | null>(null);

  const stale =
    revision !== (initial?.revision ?? null);

  const endpointLocked =
    mode === "edit" &&
    initial?.credentials_provisioned === true;

  function field(
    key: keyof typeof draft,
    label: string,
    options: {
      placeholder?: string;
      numeric?: boolean;
      disabled?: boolean;
    } = {},
  ) {
    return (
      <label className="block text-sm font-medium">
        {label}

        <input
          type={options.numeric ? "number" : "text"}
          value={draft[key]}
          placeholder={options.placeholder}
          disabled={options.disabled}
          step={options.numeric ? 1 : undefined}
          autoComplete="off"
          spellCheck={false}
          className={inputClass}
          onChange={(event) => {
            setDraft((previous) => ({
              ...previous,
              [key]: event.target.value,
            }));

            setError(null);
          }}
        />
      </label>
    );
  }

  function handleSubmit(
    event: FormEvent<HTMLFormElement>,
  ): void {
    event.preventDefault();

    if (blocked || stale) {
      return;
    }

    const config: ConnectorConfig = {
      name: draft.name,
      type: "proxmox",
      address: draft.address,
      port: Number(draft.port),
      server_name: draft.server_name,
      interval_seconds: Number(
        draft.interval_seconds,
      ),
      timeout_seconds: Number(
        draft.timeout_seconds,
      ),
    };

    if (!isConnectorConfig(config)) {
      setError(
        "Check the name, private IPv4 address, port, TLS server name, interval and timeout.",
      );

      return;
    }

    if (mode === "create") {
      onSave({
        mode: "create",
        config,
      });

      return;
    }

    if (revision === null) {
      return;
    }

    const update: ConnectorUpdateRequest = {
      ...config,
      expected_revision: revision,
    };

    if (mode === "edit") {
      onSave({
        mode: "edit",
        request: update,
      });

      return;
    }

    const form = event.currentTarget;
    const values = new FormData(form);

    const request: ConnectorCredentialRequest = {
      ...update,

      token_id: String(
        values.get("token_id") ?? "",
      ),

      token_secret: String(
        values.get("token_secret") ?? "",
      ),

      trust_mode: trustMode,

      ca_bundle:
        trustMode === "custom"
          ? String(values.get("ca_bundle") ?? "")
          : "",
    };

    if (!isConnectorCredentialRequest(request)) {
      setError(
        "Enter a valid Proxmox API token ID, token secret and certificate trust configuration.",
      );

      return;
    }

    // Remove submitted credentials from the form.
    // JavaScript strings cannot be reliably zeroized.
    form.reset();

    onSave({
      mode: "credentials",
      request,
    });
  }

  const title =
    mode === "create"
      ? "Create connector"
      : mode === "edit"
        ? "Edit configuration"
        : "Configure credentials";

  return (
    <form
      method="post"
      autoComplete="off"
      noValidate
      aria-label={title}
      onSubmit={handleSubmit}
      className="rounded-xl border border-rack-border bg-rack-surface p-5 sm:p-6"
    >
      <h2 className="mb-5 text-lg font-medium">
        {title}
      </h2>

      {error && (
        <StatusNotice tone="error">
          {error}
        </StatusNotice>
      )}

      {stale && (
        <StatusNotice tone="warning">
          The connector configuration has changed.
          Cancel and reopen this form before saving.
        </StatusNotice>
      )}

      {endpointLocked && (
        <StatusNotice>
          Changing the address, port or TLS identity
          requires replacing the connector credentials.
        </StatusNotice>
      )}

      <fieldset
        disabled={blocked || stale}
        className="space-y-5"
      >
        <label className="block text-sm font-medium">
          Platform

          <input
            value="Proxmox VE"
            readOnly
            className={inputClass}
          />
        </label>

        {field("name", "Connector name", {
          placeholder: "Proxmox Homelab",
        })}

        <div className="grid gap-5 sm:grid-cols-2">
          {field("address", "Target IPv4 address", {
            placeholder: "192.168.1.10",
            disabled: endpointLocked,
          })}

          {field("port", "HTTPS port", {
            numeric: true,
            disabled: endpointLocked,
          })}
        </div>

        {field("server_name", "TLS server name", {
          placeholder: "pve.home.arpa",
          disabled: endpointLocked,
        })}

        <p className="text-xs text-rack-muted">
          Leave the TLS server name empty to verify
          the certificate against the target IP address.
        </p>

        <div className="grid gap-5 sm:grid-cols-2">
          {field(
            "interval_seconds",
            "Collection interval (seconds)",
            { numeric: true },
          )}

          {field(
            "timeout_seconds",
            "Collection timeout (seconds)",
            { numeric: true },
          )}
        </div>

        <p className="text-xs text-rack-muted">
          Interval: 30–86400 seconds.
          Timeout: 1–30 seconds and less than the interval.
        </p>

        {mode === "credentials" && (
          <section className="space-y-5 border-t border-rack-border pt-5">
            <h3 className="font-medium">
              Proxmox API credentials
            </h3>

            <p className="text-sm text-rack-muted">
              Use a read-only Proxmox API token with
              the permissions required to observe
              your infrastructure.
            </p>

            <label className="block text-sm font-medium">
              API token ID

              <input
                name="token_id"
                type="text"
                placeholder="rackos@pve!monitoring"
                autoComplete="off"
                spellCheck={false}
                className={inputClass}
              />
            </label>

            <label className="block text-sm font-medium">
              API token secret

              <input
                name="token_secret"
                type="password"
                autoComplete="new-password"
                spellCheck={false}
                className={inputClass}
              />
            </label>

            <label className="block text-sm font-medium">
              Certificate trust

              <select
                value={trustMode}
                className={inputClass}
                onChange={(event) => {
                  setTrustMode(
                    event.target.value as ConnectorTrustMode,
                  );
                }}
              >
                <option value="system">
                  Appliance system trust
                </option>

                <option value="custom">
                  Custom CA certificate
                </option>
              </select>
            </label>

            {trustMode === "custom" && (
              <label className="block text-sm font-medium">
                CA certificate bundle (PEM)

                <textarea
                  name="ca_bundle"
                  rows={8}
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="-----BEGIN CERTIFICATE-----"
                  className={`${inputClass} font-mono`}
                />
              </label>
            )}

            <StatusNotice tone="warning">
              Saving credentials leaves the connector
              disabled. Enable collection separately
              after reviewing the configuration.
              Existing credentials cannot be retrieved
              through the console.
            </StatusNotice>
          </section>
        )}

        <button
          type="submit"
          className={buttonClass}
        >
          {mode === "create"
            ? "Create connector"
            : mode === "edit"
              ? "Save configuration"
              : "Save credentials"}
        </button>
      </fieldset>

      <button
        type="button"
        onClick={onCancel}
        className="mt-4 rounded-lg border border-rack-border px-4 py-2.5 text-sm"
      >
        Cancel
      </button>
    </form>
  );
}