
import {
  useId,
  useState,
  type FormEvent,
} from "react";

import {
  Link,
} from "react-router";

import type {
  MonitoringCheckConfig,
  MonitoringCheckType,
} from "@rackos/api-client";

import {
  StatusNotice,
} from "../../components/StatusNotice";

import {
  changeMonitoringDraftType,
  createMonitoringDraft,
  validateMonitoringDraft,
  type MonitoringDraft,
} from "./monitoringForm";

interface MonitoringCheckFormProps {
  initialConfig?: MonitoringCheckConfig;

  submitLabel: string;

  cancelTo: string;

  disabled?: boolean;

  busy?: boolean;

  onSubmit(
    config: MonitoringCheckConfig,
  ): void | Promise<void>;
}

type TextField =
  Exclude<keyof MonitoringDraft, "type">;

const inputClass = [
  "min-h-11 w-full rounded-lg",
  "border border-rack-border",
  "bg-rack-background px-3 py-2.5",
  "text-sm text-rack-primary",
  "placeholder:text-rack-muted",
  "disabled:cursor-not-allowed",
  "disabled:opacity-50",
].join(" ");

const labelClass =
  "mb-2 block text-sm font-medium";

const hintClass =
  "mt-2 text-xs leading-relaxed text-rack-muted";

export function MonitoringCheckForm({
  initialConfig,
  submitLabel,
  cancelTo,
  disabled = false,
  busy = false,
  onSubmit,
}: MonitoringCheckFormProps) {
  const prefix = useId();

  const [draft, setDraft] =
    useState<MonitoringDraft>(
      () =>
        createMonitoringDraft(
          initialConfig,
        ),
    );

  const [errors, setErrors] =
    useState<string[]>([]);

  function changeField(
    field: TextField,
    value: string,
  ): void {
    setDraft((previous) => ({
      ...previous,
      [field]: value,
    }));

    setErrors([]);
  }

  function changeProtocol(
    type: MonitoringCheckType,
  ): void {
    setDraft((previous) =>
      changeMonitoringDraftType(
        previous,
        type,
      ),
    );

    setErrors([]);
  }

  function handleSubmit(
    event: FormEvent<HTMLFormElement>,
  ): void {
    event.preventDefault();

    if (disabled || busy) {
      return;
    }

    const validation =
      validateMonitoringDraft(
        draft,
      );

    if (!validation.valid) {
      setErrors(validation.errors);
      return;
    }

    setErrors([]);

    void onSubmit(validation.config);
  }

  function textField(
    field: TextField,
    label: string,
    hint: string,
    placeholder: string,
    numeric = false,
  ) {
    const id = `${prefix}-${field}`;
    const hintID = `${id}-hint`;

    return (
      <div className="min-w-0">
        <label
          htmlFor={id}
          className={labelClass}
        >
          {label}
        </label>

        <input
          id={id}
          name={field}
          type="text"

          value={draft[field]}

          placeholder={placeholder}

          inputMode={
            numeric
              ? "numeric"
              : "text"
          }

          dir={
            field === "name"
              ? "auto"
              : "ltr"
          }

          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}

          required={
            field !== "server_name"
          }

          aria-describedby={hintID}

          onChange={(event) => {
            changeField(
              field,
              event.target.value,
            );
          }}

          className={inputClass}
        />

        <p
          id={hintID}
          className={hintClass}
        >
          {hint}
        </p>
      </div>
    );
  }

  return (
    <form
      aria-label="Monitoring configuration"

      aria-busy={busy}

      method="post"

      noValidate

      onSubmit={handleSubmit}

      className="min-w-0 rounded-xl border border-rack-border bg-rack-surface p-5 sm:p-6"
    >
      <h2 className="text-lg font-medium">
        Configuration
      </h2>

      {errors.length > 0 && (
        <div className="mt-5">
          <StatusNotice tone="error">
            <p className="font-medium">
              Invalid monitoring configuration
            </p>

            <ul className="mt-2 list-disc space-y-1 pl-5">
              {errors.map((error) => (
                <li key={error}>
                  {error}
                </li>
              ))}
            </ul>
          </StatusNotice>
        </div>
      )}

      <fieldset
        disabled={disabled || busy}
        className="mt-6 min-w-0 space-y-6"
      >
        {textField(
          "name",
          "Check name",
          "Maximum 128 UTF-8 bytes. No leading or trailing whitespace or control characters.",
          "NAS HTTPS",
        )}

        <div>
          <label
            htmlFor={`${prefix}-type`}
            className={labelClass}
          >
            Protocol
          </label>

          <select
            id={`${prefix}-type`}
            name="type"

            value={draft.type}

            onChange={(event) => {
              changeProtocol(
                event.target.value as
                  MonitoringCheckType,
              );
            }}

            className={inputClass}
          >
            <option value="tcp">
              TCP
            </option>

            <option value="http">
              HTTP
            </option>

            <option value="https">
              HTTPS
            </option>
          </select>

          <p className={hintClass}>
            TCP verifies connectivity. HTTP checks
            the response status. HTTPS additionally
            verifies the TLS certificate and identity.
          </p>
        </div>

        <div className="grid gap-6 sm:grid-cols-2">
          {textField(
            "address",
            "Target address",
            "Private IPv4 literal only. Hostnames and public IP addresses are not supported.",
            "192.168.1.10",
          )}

          {textField(
            "port",
            "Target port",
            "Integer from 1 through 65535.",
            "443",
            true,
          )}
        </div>

        {draft.type !== "tcp" &&
          textField(
            "path",
            "HTTP request path",
            "Must begin with /. Use letters, numbers, slashes, periods, hyphens, underscores, or tildes. No query strings, escaped characters, repeated slashes, or dot segments. Maximum 1024 bytes.",
            "/health",
          )}

        {draft.type === "https" &&
          textField(
            "server_name",
            "TLS server name",
            "Optional lowercase ASCII DNS name, maximum 253 bytes. If empty, the target IP is verified. This does not change the connection destination.",
            "nas.home.arpa",
          )}

        <div className="grid gap-6 sm:grid-cols-2">
          {textField(
            "interval_seconds",
            "Execution interval (seconds)",
            "Integer from 30 through 86400 seconds.",
            "60",
            true,
          )}

          {textField(
            "timeout_seconds",
            "Execution timeout (seconds)",
            "Integer from 1 through 10 seconds. Must be shorter than the interval.",
            "5",
            true,
          )}
        </div>
      </fieldset>

      <div className="mt-6 rounded-lg border border-rack-warning/30 bg-rack-warning/5 p-4 text-sm leading-relaxed text-rack-warning">
        Configuration does not grant outbound
        network permissions. Execution remains
        subject to the appliance destination policy.

        TLS certificate verification cannot be
        disabled for HTTPS checks.
      </div>

      <footer className="mt-6 flex flex-wrap items-center justify-end gap-3 border-t border-rack-border pt-5">
        <Link
          to={cancelTo}
          className="inline-flex min-h-11 items-center rounded-lg border border-rack-border px-4 py-2 text-sm font-medium text-rack-muted hover:border-rack-accent hover:text-rack-primary"
        >
          Cancel
        </Link>

        <button
          type="submit"

          disabled={disabled || busy}

          className="min-h-11 rounded-lg bg-rack-accent px-5 py-2 text-sm font-semibold text-rack-background hover:brightness-110 disabled:cursor-not-allowed disabled:opacity-50"
        >
          {busy
            ? "Processing..."
            : submitLabel}
        </button>
      </footer>
    </form>
  );
}
