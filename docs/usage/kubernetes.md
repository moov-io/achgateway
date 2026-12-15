---
layout: page
title: Usage | Kubernetes
hide_hero: true
show_sidebar: false
menubar: docs-menu
---

# Kubernetes

There is no Helm chart for ACHGateway. This page has example manifests that you can copy and change. They use the [`moov/achgateway` image](https://hub.docker.com/r/moov/achgateway/).

Read these points before you deploy:

- ACHGateway keeps the files that wait for a cutoff on a local directory. The example mounts a PersistentVolumeClaim on `/data` and sets `Upload.Merging.Directory` to `/data/storage/`. Without a volume, the queued files are lost when the pod is replaced.
- The directory is local to one pod. Run **one replica** with the `Recreate` strategy, so two pods never use the same volume. For more than one replica, read [Merging](../../ops/merging/) and [Shards](../../concepts/shards/) first.
- The admin port (`9494`) has no authentication. Do not put it on a public Service or Ingress.
- Put secrets (passwords, API keys) in a Secret and load it with `APP_CONFIG_SECRETS`, which is a second configuration file that overrides `APP_CONFIG`.
- ACHGateway does not use the `HTTP_PORT` and `HEALTH_PORT` environment variables of the image to listen. Set `Inbound.HTTP.BindAddress` and `Admin.BindAddress` in the configuration. See [Docker](../docker/#ports-and-health-checks).

## Configuration

This example has no `Database` section, so ACHGateway does not record the accepted files. It does not check that a file ID is new. If a client reuses a shard and file ID before the cutoff, the second file replaces the first queued file. Add a MySQL or Spanner `Database` section for production, or use this example only where file IDs are unique. A `Database` section skips a file ID that is used again, but it does not find two IDs that give the same queued file name. ACHGateway removes one trailing `.ach` from the file ID when it writes the queued file, and the HTTP API removes one trailing `.ach` before it records the file. Over Kafka, `X` and `X.ach` use the same queued path, and over the HTTP API, `X` and `X.ach.ach` use the same queued path. In both cases the second file replaces the first. Do not use such IDs. Also do not use a file ID that contains `/` or a `.` or `..` path segment, because the queued path is cleaned and two different IDs can use the same path.

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: achgateway-config
data:
  config.yml: |
    ACHGateway:
      Admin:
        BindAddress: ":9494"
      Inbound:
        HTTP:
          BindAddress: ":8484"
        Kafka:
          brokers:
            - "kafka:9092"
          group: "achgateway"
          topic: "ach.outgoing-files"
      Events:
        Stream:
          Kafka:
            Brokers:
              - "kafka:9092"
            Topic: "ach.odfi-file-events"
      Sharding:
        Shards:
          - name: "testing"
            cutoffs:
              timezone: "America/New_York"
              windows:
                - "10:30"
                - "16:30"
            uploadAgent: "sftp"
            output:
              format: "nacha"
        Mappings:
          - shardKey: "foo"
            shardName: "testing"
        Default: "testing"
      Upload:
        # The agents are in the Secret below, because they contain the password.
        merging:
          directory: "/data/storage/"
---
apiVersion: v1
kind: Secret
metadata:
  name: achgateway-secrets
stringData:
  secrets.yml: |
    ACHGateway:
      Upload:
        agents:
          - id: "sftp"
            sftp:
              hostname: "sftp.example.com:22"
              username: "demo"
              password: "change-me"
            paths:
              inbound: "/inbound/"
              outbound: "/outbound/"
              reconciliation: "/reconciliation/"
              return: "/returned/"
```

The second configuration file replaces a list from the first file, it does not merge the items of the list. Put the whole `agents` entry in the Secret, not only the password.

## Storage, Deployment and Services

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: achgateway-data
spec:
  accessModes:
    - ReadWriteOnce
  resources:
    requests:
      storage: 1Gi
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: achgateway
spec:
  replicas: 1
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app: achgateway
  template:
    metadata:
      labels:
        app: achgateway
    spec:
      # Gives HTTP requests that are in progress, such as /trigger-cutoff, time to finish
      # before Kubernetes sends SIGKILL. ACHGateway does not wait for a scheduled cutoff that is running.
      terminationGracePeriodSeconds: 60
      containers:
        - name: achgateway
          image: moov/achgateway:latest # Use a release tag, such as v0.38.0
          ports:
            - name: http
              containerPort: 8484
            - name: admin
              containerPort: 9494
          env:
            - name: APP_CONFIG
              value: /configs/config.yml
            - name: APP_CONFIG_SECRETS
              value: /secrets/secrets.yml
          # No port is open until ACHGateway is connected to Kafka (and to the database,
          # if one is set), so allow time for that before the liveness probe starts.
          startupProbe:
            httpGet:
              path: /live
              port: admin
            periodSeconds: 5
            failureThreshold: 30
          livenessProbe:
            httpGet:
              path: /live
              port: admin
          readinessProbe:
            httpGet:
              path: /ready
              port: admin
          volumeMounts:
            - name: config
              mountPath: /configs
              readOnly: true
            - name: secrets
              mountPath: /secrets
              readOnly: true
            - name: data
              mountPath: /data
      volumes:
        - name: config
          configMap:
            name: achgateway-config
        - name: secrets
          secret:
            secretName: achgateway-secrets
        - name: data
          persistentVolumeClaim:
            claimName: achgateway-data
---
# Public API. Expose it only to the services that submit files.
apiVersion: v1
kind: Service
metadata:
  name: achgateway
spec:
  selector:
    app: achgateway
  ports:
    - name: http
      port: 8484
      targetPort: http
---
# Admin API (cutoff triggers, metrics). Keep it inside the cluster.
apiVersion: v1
kind: Service
metadata:
  name: achgateway-admin
spec:
  selector:
    app: achgateway
  ports:
    - name: admin
      port: 9494
      targetPort: admin
```

After the pod is ready, forward the ports to your computer. Run these commands from the repository root:

```sh
kubectl port-forward service/achgateway 8484:8484 &
kubectl port-forward service/achgateway-admin 9494:9494 &

curl -sS -XPOST "http://localhost:8484/shards/foo/files/f6" --data @./testdata/ppd-debit.ach
curl -sS -XPUT "http://localhost:9494/trigger-cutoff" --data '{"shardNames":["testing"]}'
```

Scrape `achgateway-admin:9494/metrics` for [Prometheus metrics](../../metrics/). When Kubernetes stops the pod it sends `SIGTERM`. See [Stopping the container](../docker/#stopping-the-container) for what ACHGateway does with work that is in progress.
