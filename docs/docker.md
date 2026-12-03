# Install RackOS with Docker

RackOS is a local-first infrastructure monitoring appliance
for home labs.

## Requirements

- Docker with Docker Compose.
- Docker Desktop users must enable host networking under
  Settings > Resources > Network.
- An available TCP port 8080.

## Installation

Download the RackOS `compose.yaml` file into a new directory.

Pull the image:

```bash
docker compose pull
```

Initialize the database:

```bash
docker compose run --rm rackos
```

The appliance will exit and request administrator setup.
This is expected.

Create your administrator account and choose a password:

```bash
docker compose run --rm rackos rackosctl admin init --username admin --confirm-offline
```

Initialize connector credential protection:

```bash
docker compose run --rm rackos rackosctl connectors init-key --confirm-offline
```

Start RackOS:

```bash
docker compose up -d
```

## Access the Web Console

Export the appliance's management CA certificate:

```bash
docker compose cp rackos:/var/lib/rackos/data/management-pki/ca.crt ./rackos-management-ca.crt
```

Trust this certificate in your operating system or browser.

Open https://127.0.0.1:8080 and sign in using your
administrator account.

Management access is currently restricted to the Docker host.

## Configure Monitoring

Create a `.env` file alongside `compose.yaml` containing
the networks RackOS is permitted to monitor.

For example:

```env
RACKOS_MONITORING_ALLOWED_NETWORKS=192.168.1.0/24
RACKOS_CONNECTOR_ALLOWED_NETWORKS=192.168.1.0/24
```

Replace these addresses with your actual network ranges.

Apply the configuration:

```bash
docker compose up -d
```

## Update RackOS

Back up your appliance data before updating.

```bash
docker compose pull
docker compose up -d
```

## Troubleshooting

Check the container status and logs:

```bash
docker compose ps
docker compose logs --tail=100 rackos
```

If the console is unreachable on Docker Desktop, verify
that host networking is enabled.

## Persistent Data

RackOS stores its configuration, credentials, certificates,
and monitoring history in a persistent Docker volume.

Do not run `docker compose down -v` unless you intend
to permanently delete your appliance data.