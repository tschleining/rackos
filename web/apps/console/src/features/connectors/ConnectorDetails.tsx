import { useState } from "react";

import {
  type ConnectorID,
} from "@rackos/api-client";

import { api } from "../../app/services";

import {
  useConnector,
} from "../../hooks/useConnectors";

import {
  PageState,
} from "../../components/PageState";

import {
  QueryFailureNotice,
  StatusNotice,
} from "../../components/StatusNotice";

import {
  ConnectorForm,
  type ConnectorFormSubmission,
} from "./ConnectorForm";

import {
  useConnectorMutation,
} from "./ConnectorMutationProvider";

import {
  ConnectorResources,
} from "./ConnectorResources";

import {
  ConnectorHistory,
} from "./ConnectorHistory";

const panelClass =
  "rounded-xl border border-rack-border bg-rack-surface p-5 sm:p-6";

const buttonClass =
  "rounded-lg border border-rack-border px-4 py-2.5 text-sm font-medium hover:border-rack-accent disabled:cursor-not-allowed disabled:opacity-50";

const dangerClass =
  `${buttonClass} text-rack-danger`;

const availabilityLabels = {
  unknown: "Awaiting collection",
  available: "Available",
  unavailable: "Unavailable",
  disabled: "Disabled",
};

export function ConnectorDetails({
  id,
  onClose,
}: {
  id: ConnectorID;
  onClose(): void;
}) {
  const query = useConnector(id);

  const mutation = useConnectorMutation();

  const [form, setForm] =
    useState<"edit" | "credentials" | null>(
      null,
    );

  const connector = query.data;

  const ready =
    query.isSuccess &&
    !query.isFetching &&
    !query.isPaused &&
    !mutation.blocked;

  if (connector === undefined) {
    return (
      <>
        <QueryFailureNotice
          query={query}
          resource="connector details"
          hasData={false}
        />

        <PageState
          title={
            query.isPending
              ? "Loading connector"
              : "Connector unavailable"
          }
          description="Retrieve the current connector configuration."
          loading={
            query.isPending &&
            !query.isPaused
          }
          error={query.isError}
          onRetry={() => {
            void query.refetch();
          }}
        />
      </>
    );
  }

  const revision = connector.revision;

  function save(
    submission: ConnectorFormSubmission,
  ): void {
    if (!ready) {
      return;
    }

    if (submission.mode === "edit") {
      void mutation.submit(
        async (signal) => {
          const updated =
            await api.updateConnector(
              id,
              submission.request,
              { signal },
            );

          return updated.id;
        },

        id,
        "Connector configuration updated.",
      );
    } else if (
      submission.mode === "credentials"
    ) {
      void mutation.submit(
        async (signal) => {
          const updated =
            await api.replaceConnectorCredentials(
              id,
              submission.request,
              { signal },
            );

          return updated.id;
        },

        id,
        "Credentials saved. Collection is disabled until explicitly enabled.",
      );
    } else {
      return;
    }

    setForm(null);
  }

  function changeEnabled(
    enabled: boolean,
  ): void {
    if (!ready) {
      return;
    }

    void mutation.submit(
      async (signal) => {
        const updated = enabled
          ? await api.enableConnector(
              id,
              revision,
              { signal },
            )
          : await api.disableConnector(
              id,
              revision,
              { signal },
            );

        return updated.id;
      },

      id,

      enabled
        ? "Connector enabled."
        : "Connector disabled.",
    );
  }

  function removeCredentials(): void {
    if (
      !ready ||
      !window.confirm(
        "Remove the stored credentials and disable this connector?",
      )
    ) {
      return;
    }

    void mutation.submit(
      async (signal) => {
        const updated =
          await api.removeConnectorCredentials(
            id,
            revision,
            { signal },
          );

        return updated.id;
      },

      id,
      "Connector credentials removed.",
    );
  }

  function deleteConnector(): void {
    if (
      !ready ||
      !window.confirm(
        "Permanently delete this connector, its credentials, resources and collection history?",
      )
    ) {
      return;
    }

    void mutation.submit(
      async (signal) => {
        await api.deleteConnector(
          id,
          revision,
          { signal },
        );

        return id;
      },

      id,
      "Connector deleted.",
    );

    onClose();
  }

  const fields = [
    ["Platform", "Proxmox VE"],

    [
      "Destination",
      `${connector.address}:${connector.port}`,
    ],

    [
      "TLS verification identity",
      connector.server_name ||
        connector.address,
    ],

    [
      "Collection interval",
      `${connector.interval_seconds} seconds`,
    ],

    [
      "Collection timeout",
      `${connector.timeout_seconds} seconds`,
    ],

    [
      "Credentials",
      connector.credentials_provisioned
        ? "Configured"
        : "Not configured",
    ],

    ["Configuration revision", revision],

    [
      "Credential generation",
      connector.credential_generation,
    ],
  ];

  return (
    <div className="space-y-6">
      <QueryFailureNotice
        query={query}
        resource="connector details"
        hasData
      />

      <section className={panelClass}>
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="min-w-0">
            <h2 className="break-all text-xl font-semibold">
              {connector.name}
            </h2>

            <p className="mt-1 text-sm text-rack-muted">
              Proxmox VE
            </p>
          </div>

          <span
            className={
              connector.availability === "available"
                ? "rounded-lg bg-rack-success/10 px-3 py-2 text-sm text-rack-success"
                : connector.availability === "unavailable"
                  ? "rounded-lg bg-rack-danger/10 px-3 py-2 text-sm text-rack-danger"
                  : "rounded-lg bg-rack-background px-3 py-2 text-sm text-rack-muted"
            }
          >
            {
              availabilityLabels[
                connector.availability
              ]
            }
          </span>
        </div>

        <dl className="mt-6 grid gap-5 sm:grid-cols-2">
          {fields.map(([label, value]) => (
            <div
              key={label}
              className="min-w-0"
            >
              <dt className="text-xs font-medium text-rack-muted">
                {label}
              </dt>

              <dd className="mt-1 break-all text-sm">
                {value}
              </dd>
            </div>
          ))}
        </dl>

        <div className="mt-6 flex flex-wrap gap-3 border-t border-rack-border pt-5">
          <button
            type="button"
            disabled={!ready || form !== null}
            className={buttonClass}
            onClick={() => setForm("edit")}
          >
            Edit configuration
          </button>

          <button
            type="button"
            disabled={!ready || form !== null}
            className={buttonClass}
            onClick={() => setForm("credentials")}
          >
            {connector.credentials_provisioned
              ? "Replace credentials"
              : "Configure credentials"}
          </button>

          <button
            type="button"
            disabled={
              !ready ||
              form !== null ||
              (
                !connector.enabled &&
                !connector.credentials_provisioned
              )
            }
            className={buttonClass}
            onClick={() => {
              changeEnabled(!connector.enabled);
            }}
          >
            {connector.enabled
              ? "Disable collection"
              : "Enable collection"}
          </button>
        </div>
      </section>

      {form !== null && (
        <ConnectorForm
          key={form}
          mode={form}
          initial={connector}
          blocked={!ready}
          onSave={save}
          onCancel={() => setForm(null)}
        />
      )}

      <section className={panelClass}>
        <h3 className="font-medium">
          Latest collection
        </h3>

        {connector.latest_collection === null ? (
          <p className="mt-3 text-sm text-rack-muted">
            No collection results yet.
          </p>
        ) : (
          <dl className="mt-4 grid gap-4 sm:grid-cols-2">
            <div>
              <dt className="text-xs text-rack-muted">
                Outcome
              </dt>

              <dd className="mt-1 text-sm capitalize">
                {
                  connector.latest_collection
                    .classification
                    .replaceAll("_", " ")
                }
              </dd>
            </div>

            <div>
              <dt className="text-xs text-rack-muted">
                Last completed
              </dt>

              <dd className="mt-1 text-sm">
                <time
                  dateTime={
                    connector.latest_collection
                      .completed_at
                  }
                >
                  {
                    new Date(
                      connector.latest_collection
                        .completed_at,
                    ).toLocaleString()
                  }
                </time>
              </dd>
            </div>

            <div>
              <dt className="text-xs text-rack-muted">
                Observed resources
              </dt>

              <dd className="mt-1 text-sm">
                {
                  connector.latest_collection
                    .resource_count ?? "—"
                }
              </dd>
            </div>

            <div>
              <dt className="text-xs text-rack-muted">
                Snapshot freshness
              </dt>

              <dd className="mt-1 text-sm capitalize">
                {connector.freshness}
              </dd>
            </div>
          </dl>
        )}

        {connector.latest_collection?.classification ===
          "policy_denied" && (
          <div className="mt-5">
            <StatusNotice tone="warning">
              The appliance network policy denied
              access to this destination. Verify
              RACKOS_CONNECTOR_ALLOWED_NETWORKS
              in the appliance configuration.
            </StatusNotice>
          </div>
        )}

        {connector.latest_collection?.classification ===
          "tls_verification_failure" && (
          <div className="mt-5">
            <StatusNotice tone="warning">
              Verify the configured TLS identity
              and certificate authority.
            </StatusNotice>
          </div>
        )}
      </section>

      <ConnectorResources
        connector={connector}
        outdated={
          query.isError ||
          query.isPaused ||
          mutation.blocked
        }
      />

      <ConnectorHistory
        id={connector.id}
        enabled={
          query.isSuccess &&
          !query.isPaused &&
          !mutation.blocked
        }
      />

      <section className={panelClass}>
        <h3 className="font-medium text-rack-danger">
          Administration
        </h3>

        <p className="mt-2 text-sm text-rack-muted">
          Removing credentials disables collection.
          Deleting the connector also removes its
          retained resources and collection history.
        </p>

        <div className="mt-5 flex flex-wrap gap-3">
          <button
            type="button"
            disabled={
              !ready ||
              form !== null ||
              !connector.credentials_provisioned
            }
            className={dangerClass}
            onClick={removeCredentials}
          >
            Remove credentials
          </button>

          <button
            type="button"
            disabled={!ready || form !== null}
            className={dangerClass}
            onClick={deleteConnector}
          >
            Delete connector
          </button>
        </div>
      </section>
    </div>
  );
}