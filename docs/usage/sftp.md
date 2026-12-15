---
layout: page
title: Usage | SFTP
hide_hero: true
show_sidebar: false
menubar: docs-menu
---

# SFTP upload walkthrough

ACH Gateway can upload merged ACH files to an SFTP server using an [Upload agent](../../config/). A ready-to-run example lives in [`examples/sftp/`](https://github.com/moov-io/achgateway/tree/master/examples/sftp).

## Configuration

The SFTP agent matches the [Upload Agents](../../config/) schema (`Hostname`, `Username`, `Password` or key, and remote `Paths`). The example maps shard key `foo` to shard name `testing` and uploads to an SFTP server. Where ACHGateway runs decides the host name:

- When ACHGateway runs on your computer, use `localhost:2222`, the port that the SFTP container publishes. [`examples/sftp/config.yml`](https://github.com/moov-io/achgateway/blob/master/examples/sftp/config.yml) does this.
- When ACHGateway runs in Docker Compose, use `sftp:22`. In a container, `localhost` is the ACHGateway container itself, so `localhost:2222` fails with `sftp: sftpConnect: dial tcp [::1]:2222: connect: connection refused`. [`examples/sftp/config.docker.yml`](https://github.com/moov-io/achgateway/blob/master/examples/sftp/config.docker.yml) does this.

The settings for a local run are:

```yaml
  Sharding:
    Shards:
      - name: "testing"
        cutoffs:
          timezone: "America/New_York"
          windows:
            - "10:30"
            - "16:30"
        uploadAgent: "local-sftp"
        output:
          format: "nacha"
    Mappings:
      - shardKey: "foo"
        shardName: "testing"
    Default: "testing"
  Upload:
    agents:
      - id: "local-sftp"
        sftp:
          hostname: "localhost:2222"
          username: "demo"
          password: "password"
        paths:
          inbound: "/inbound/"
          outbound: "/outbound/"
          reconciliation: "/reconciliation/"
          return: "/returned/"
    merging:
      directory: "./storage/"
```

`atmoz/sftp` chroots users into their home directory, so `/outbound/` is the `outbound/` folder in that home. On a server that is **not** chrooted, set `Paths` to directories that exist on that server's filesystem.

## Docker Compose (atmoz/sftp)

[`examples/sftp/docker-compose.yml`](https://github.com/moov-io/achgateway/blob/master/examples/sftp/docker-compose.yml) runs ACH Gateway and [atmoz/sftp](https://hub.docker.com/r/atmoz/sftp). ACH Gateway uses [`config.docker.yml`](https://github.com/moov-io/achgateway/blob/master/examples/sftp/config.docker.yml), which connects to `sftp:22`. It stores the queued files in `/data/storage/` on the `achgateway-data` volume. Keep this volume: the files that wait for a cutoff are lost when the container is recreated without it. The SFTP container mounts [`testdata/sftp-server/`](https://github.com/moov-io/achgateway/tree/master/testdata/sftp-server) (with `inbound/`, `outbound/`, `reconciliation/`, and `returned/`) at `/home/demo`.

From `examples/sftp/`:

```sh
docker compose up
```

From the **repository root**:

```sh
curl -sS -XPOST "http://localhost:8484/shards/foo/files/f6" --data @./testdata/ppd-debit.ach
curl -sS -XPUT "http://localhost:9494/trigger-cutoff" --data '{"shardNames":["testing"]}'
```

Uploaded files appear under `testdata/sftp-server/outbound/`. Inspect one with [`achcli`](https://github.com/moov-io/ach#command-line):

```sh
achcli ./testdata/sftp-server/outbound/<uploaded-file>.ach
```

The SFTP container changes the owner of `testdata/sftp-server/`, and the files that it receives are not owned by your user. When you are done, remove the uploaded files and restore the directory. Run these commands from `examples/sftp/`:

```sh
docker compose down
sudo chown -R "$(id -u):$(id -g)" ../../testdata/sftp-server
git clean -fd ../../testdata/sftp-server/
git checkout -- ../../testdata/sftp-server/
```

The root `docker-compose.yml` also has an `sftp` service (`atmoz/sftp` on port 2222) used for tests; it mounts `testdata/download-test` rather than `testdata/sftp-server`. Prefer `examples/sftp/` for this walkthrough.

## Without Docker

You can run ACH Gateway on your computer and point `examples/sftp/config.yml` at any SFTP server on `localhost:2222` with user `demo` / password `password` and the four path directories. A chrooted server can use the `/outbound/`-style paths above; otherwise use absolute directories on that server.
