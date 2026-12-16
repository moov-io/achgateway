---
layout: page
title: Usage | Docker
hide_hero: true
show_sidebar: false
menubar: docs-menu
---

# Docker

You can download a [docker image called `moov/achgateway`](https://hub.docker.com/r/moov/achgateway/) from Docker Hub or use this repository. Release images are published for `linux/amd64` and `linux/arm64`.

The image listens on `:8484` (public API) and `:9494` (admin / metrics) with no extra config, but **submitting and uploading files requires `Sharding` and `Upload` configuration**. The root `docker-compose.yml` only starts supporting services (MySQL, FTP, SFTP, Kafka) — it does not include an `achgateway` service.

The example that runs ACH Gateway plus FTP and Kafka is [`examples/getting-started/`](https://github.com/moov-io/achgateway/tree/master/examples/getting-started). It mounts `examples/getting-started/config.yml` via `APP_CONFIG`. To run without Docker, see [Run from source or binary](../source/). For SFTP instead of FTP, see the [SFTP walkthrough](../sftp/).

```
# From ./examples/getting-started/
$ docker compose up
```

```
achgateway-1  | ts=2026-11-16T16:10:06Z msg="public listening on :8484 for HTTP" app=achgateway level=info version=v0.39.0
achgateway-1  | ts=2026-11-16T16:10:06Z msg="listening on [::]:9494" app=achgateway level=info version=v0.39.0
```

The admin port (`:9494`) has no authentication. Do not expose it publicly.

### Ports and health checks

The image sets the environment variables `HTTP_PORT=8484` and `HEALTH_PORT=9494`. Do not use them to change the ports that ACHGateway listens on. ACHGateway does not read them. They have two effects only:

- `HTTP_PORT` and `HEALTH_PORT` set the ports in the image's `EXPOSE` lines when the image is built.
- `HEALTH_PORT` is used by the image's `HEALTHCHECK`, which runs `curl -f http://localhost:${HEALTH_PORT}/live`.

To change the listening ports, set `Inbound.HTTP.BindAddress` and `Admin.BindAddress` in your [configuration](../../config/). If you move the admin port, also set `HEALTH_PORT` to the same port (for example `-e HEALTH_PORT=9595`). If you do not, the health check calls the old port and the container is reported as unhealthy.

| Port | Path | Use |
| ---- | ---- | --- |
| `8484` (public) | `GET /ping` | Returns `PONG`. |
| `9494` (admin) | `GET /live` | Liveness. Returns `200` when the admin server is up. The image health check uses it. |
| `9494` (admin) | `GET /ready` | Readiness. Returns `200` when the admin server is up. |
| `9494` (admin) | `GET /metrics` | Prometheus [metrics](../../metrics/). |

ACHGateway opens its Kafka connections before it starts the HTTP servers. Until that is done, no port is open and the container health stays `starting`. If ACHGateway cannot connect to Kafka within 30 seconds, it writes an error and exits with a non-zero status. `/live` and `/ready` do not check the state of Kafka or of the upload agents after startup.

### Storage volume

ACHGateway writes the files that are waiting for a cutoff to the directory set by `Upload.Merging.Directory` (or `Upload.Merging.Storage.Filesystem.Directory`). This directory is inside the container, so **the files are lost when the container is removed and created again** unless the directory is on a volume.

The image declares `VOLUME /data /configs`. The examples set the directory to `/data/storage/` and mount a named volume on `/data`:

```yaml
services:
  achgateway:
    image: moov/achgateway:latest
    volumes:
      - "./config.yml:/configs/config.yml:ro"
      - "achgateway-data:/data"
    environment:
      APP_CONFIG: "/configs/config.yml"

volumes:
  achgateway-data: {}
```

Keep the volume for as long as files can be in the queue. Without the volume, a file that was accepted but not yet uploaded is lost when the container is recreated. `GET /shards/{shardName}/files` on the admin port lists the files that are waiting in a shard.

### Stopping the container

`docker stop` sends `SIGTERM`. ACHGateway logs the signal at `info` level, stops the public and admin HTTP servers, and exits with status `0`. The HTTP servers stop accepting new connections and wait for the requests that are in progress, which includes a running `/trigger-cutoff`. ACHGateway does not wait for scheduled cutoffs or for Kafka messages that are in progress:

- Files that were accepted before the signal are on disk in the storage directory. If the storage directory is on a volume, the files stay in the queue after the next start and are uploaded at the next cutoff.
- An HTTP request that is longer than the stop timeout is cut off when Docker sends `SIGKILL`. Do not send the request again to recover it: the files of the first request were moved to a new directory before the upload, so the second request can return `200` without the upload of those files. Check the `FileUploaded` events and the upload agent's `Outbound` directory first, and find the files that were not uploaded.
- ACHGateway also acknowledges a message that it rejects and can never process, for example a message with a missing or unknown event type. ACHGateway acknowledges a Kafka message after it queues the file. When `Inbound.Kafka.AutoCommit` is `true`, it acknowledges the message when it receives it, before the file is queued. A message that was in progress at shutdown can be lost in this case. After a restart, check the lag of the consumer group.
- A scheduled cutoff that is running can stop before its upload finishes, because ACHGateway exits without waiting for it. A longer stop timeout (`docker stop -t` or `stop_grace_period`) only helps requests that are in progress on the HTTP servers, such as `/trigger-cutoff`. Stop the container outside of the cutoff windows of your shards. After a restart, check the `FileUploaded` events and the upload agent's `Outbound` directory for the files of that cutoff.

### Submitting a file

Run curl from the **repository root** so `./testdata/…` resolves (those files are not inside `examples/getting-started/`).

Submit a file to achgateway (Nacha ACH format):

```
$ curl -sS -XPOST "http://localhost:8484/shards/foo/files/f6" --data @./testdata/ppd-debit.ach
```

```json
{
  "id": "f6",
  "shardKey": "foo",
  "error": "",
  "nextCutoff": "2026-11-16T16:30:00-05:00",
  "acceptedAt": "2026-11-16T16:10:06.92573243Z"
}
```

```
achgateway-1  | ts=2026-11-16T16:10:06Z msg="accepted ACH file" app=achgateway fileID=f6 level=info shardKey=foo shardName=testing version=v0.39.0
```

The URL uses shard **key** `foo`. `Sharding.Mappings` in the getting-started config maps that key to shard **name** `testing`. Cutoff triggers use shard names.

Submit a file to achgateway (moov-io ACH JSON format):

```
$ curl -sS -XPOST "http://localhost:8484/shards/foo/files/f4" --data @./testdata/ppd-valid.json
```

### Uploading files (to your ODFI)

Initiate cutoff time processing (aka upload to your ODFI) on the admin port, with the **shard name**:

```
$ curl -sS -XPUT "http://localhost:9494/trigger-cutoff" --data '{"shardNames":["testing"]}'
```

```
achgateway-1  | ts=2026-11-16T16:10:07Z msg="starting manual cutoff window processing" app=achgateway level=info shard=testing version=v0.39.0
achgateway-1  | ts=2026-11-16T16:10:07Z msg="found *upload.FTPTransferAgent agent" app=achgateway level=info shardName=testing version=v0.39.0
```

### View the uploaded file

With the getting-started FTP service, uploads land under `testdata/ftp-server/outbound/` (mounted into the FTP container). Use [`achcli` from moov-io/ach](https://github.com/moov-io/ach#command-line) from the repository root:

```
$ achcli ./testdata/ftp-server/outbound/<uploaded-file>.ach
```

The FTP container runs as `root`, so the files that it writes into `testdata/ftp-server/` are owned by `root`. The getting-started config sets `KeepRemoteFiles: true`, so the inbound job does not delete the fixture files from this directory. The inbound job runs every minute. It reads the same fixture files each time, so ACHGateway emits their events again every minute. When you are done, remove the uploaded files and restore the directory. Run these commands from `examples/getting-started/`:

```
$ docker compose down
$ sudo chown -R "$(id -u):$(id -g)" ../../testdata/ftp-server
$ git clean -fdx ../../testdata/ftp-server/outbound/
```

### Process files from your ODFI

The getting-started config enables `Inbound.ODFI`. Trigger inbound processing on the admin port:

```
$ curl -sS -XPUT "http://localhost:9494/trigger-inbound"
```
