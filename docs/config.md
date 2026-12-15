---
layout: page
title: Overview
hide_hero: true
show_sidebar: false
menubar: docs-menu
---

# Configuration

Custom configuration for this application may be specified via an environment variable `APP_CONFIG` to a configuration file that will be merged with the default configuration file. A second configuration file can be provided via `APP_CONFIG_SECRETS` that overrides fields of `APP_CONFIG`. The second file is typically used for providing secrets.

- [Default Configuration](https://github.com/moov-io/achgateway/tree/master/configs/config.default.yml)
- [Config Source Code](https://github.com/moov-io/achgateway/blob/master/internal/service/model_config.go)

### Endpoint

ACHGateway has a [`GET :9494/config` endpoint](https://moov-io.github.io/achgateway/api/#get-/config) to return the full config object.

### General Configuration

```yaml
ACHGateway:
  Admin:
    BindAddress: <string> # Example :9494
```

### Database
```yaml
  Database:
    MySQL:
      Address: <string> # Example tcp(localhost:3306)
      User: <string>
      Password: <string>
      Connections: # Optional Object
        MaxOpen: <integer>
        MaxIdle: <integer>
        MaxLifetime: <duration>
        MaxIdleTime: <duration>
      [ UseTLS: <boolean> | default = false ]
      [ TLSCAFile: <string> ]
      [ InsecureSkipVerify: <boolean> | default = false ]
      [ VerifyCAFile: <boolean> | default = false]
      TLSClientCerts:
        - CertFilePath: <string>
          KeyFilePath: <string>
    Spanner:
      Project: <string>
      Instance: <string>
      [ DisableCleanStatements: <boolean> | default = false ]
    DatabaseName: <string>
```

The database is optional. Without it, ACHGateway keeps the shard mappings from `Sharding.Mappings` in memory and does not store file records. In this mode the cancel response has no `reason`. Set either `MySQL` or `Spanner`. The [migrations](https://github.com/moov-io/achgateway/tree/master/migrations) exist for MySQL and Spanner only. The config loader also accepts a `Postgres` section from [moov-io/base](https://github.com/moov-io/base/tree/master/database), but ACHGateway does not open it and has no Postgres migrations.

### Inbound
```yaml
  Inbound:
    HTTP:
      BindAddress: <string> # Example :8484
      TLS:
        [ CertFile: <filename> ]
        [ KeyFile: <filename> ]
      # Limits the size of a submitted file in bytes. Zero means no limit.
      # ACHGateway cuts off a larger body at this size, and the file then fails to parse.
      [ MaxBodyBytes: <number> | default = 0 ]
      Transform:
        Encoding:
          [ Base64: <boolean> | default = false ]
          [ Compress: <boolean> | default = false ]
        Encryption:
          AES:
            [ Key: <string> | default = "" ]
    # InMem is for tests only. Do not use it in a deployment.
    # The HTTP API already uses an in-memory topic, "mem://achgateway", inside the process.
    # Any other URL fails at startup: no topic "<name>" has been created.
    # The URL "mem://achgateway" adds a second subscription to the HTTP topic, so
    # ACHGateway handles every submitted or canceled file twice.
    InMem:
      [ URL: <string> ]
    Kafka:
      Brokers:
        - <string>
      Key: <string>
      Secret: <string>
      [ Group: <string> | default = "" ]
      Topic: <string>
      TLS: <boolean>
      AutoCommit: <boolean>
      [ SASLMechanism: <string> | default = "PLAIN" ]
      Provider:
        AWS:
          [ Region: <string> | default = "" ]
          [ Profile: <string> | default = "" ]
          [ RoleARN: <string> | default = "" ]
          [ SessionName: <string> | default = "" ]
      Transform:
        Encoding:
          [ Base64: <boolean> | default = false ]
          [ Compress: <boolean> | default = false ]
        Encryption:
          AES:
            [ Key: <string> | default = "" ]
      Consumer: {}
      Producer:
        [ MaxMessageBytes: <number> | default = 1048576 ]
    ODFI:
      Audit:
        ID: <string>
        # BucketURI is the audit trail blob storage location.
        # Supported backends include AWS S3, Google Cloud Storage, and local filesystem/NAS via file:// URLs.
        # See https://gocloud.dev/howto/blob/ for provider-specific configuration details.
        # Example: s3://my-bucket?region=us-west-1 OR gcs://my-bucket/ OR file:///mnt/ach-audit
        BucketURI: <string>
        BasePath: <string> # Example: "incoming"
        GPG: # Optional, but recommended
          KeyFile: <string>
          Signer:
            KeyFile: <string>
            KeyPassword: <string>
      Processors:
        Corrections:
          [ Enabled: <boolean> | default = false]
          # Partial filename to match on. Example: "CORRECTION_"
          [ PathMatcher: <string> | default = "" ]
        Incoming:
          [ Enabled: <boolean> | default = false]
          # Partial filename to match on. Example: "CORRECTION_"
          [ PathMatcher: <string> | default = "" ]
          # Booleans to skip emitting events for files containing the specified record type
          [ ExcludeCorrections: <boolean> | default = false ]
          [ ExcludePrenotes: <boolean> | default = false ]
          [ ExcludeReturns: <boolean> | default = false ]
          [ ExcludeReconciliations: <boolean> | default = false ]
        Reconciliation:
          [ Enabled: <boolean> | default = false ]
          # Partial filename to match on. Example: "RECON_"
          [ PathMatcher: <string> | default = "" ]
          [ ProduceFileEvents: <boolean> | default = false ]
          [ ProduceEntryEvents: <boolean> | default = false ]
        Prenotes:
          [ Enabled: <boolean> | default = false]
          # Partial filename to match on. Example: "PRENOTE_"
          [ PathMatcher: <string> | default = "" ]
        Returns:
          [ Enabled: <boolean> | default = false]
          # Partial filename to match on. Example: "RET_"
          [ PathMatcher: <string> | default = "" ]
        Validation:
          # See moov-io/ach's ValidateOpts for the full list of options
      Interval: <duration>
      ShardNames:
        - <string>
      Storage:
        [ Directory: <string> | default = "storage" ]
        [ CleanupLocalDirectory: <boolean> | default = false]
        # When false, ACHGateway deletes each downloaded file from the remote server
        # after the processing pass finishes without error. This also deletes a file
        # that no processor handles. To keep the files, set this to true. If
        # CleanupLocalDirectory is true and Audit is not configured, no copy remains.
        [ KeepRemoteFiles: <boolean> | default = false]
        [ RemoveZeroByteFiles: <boolean> | default = false]
```

### Eventing
```yaml
  Events:
    Stream:
      # InMem is for tests only. Events go to an in-memory topic inside the process
      # and nothing outside of the process receives them.
      InMem:
        [ URL: <string> ]
      Kafka:
        Brokers:
          - <string>
        Key: <string>
        Secret: <string>
        Topic: <string>
        [ TLS: <boolean> | default = false ]
        [ AutoCommit: <boolean> | default = false ]
        [ SASLMechanism: <string> | default = "PLAIN" ]
        Provider:
          AWS:
            [ Region: <string> | default = "" ]
            [ Profile: <string> | default = "" ]
            [ RoleARN: <string> | default = "" ]
            [ SessionName: <string> | default = "" ]
    Webhook:
      [ Endpoint: <string> | default = "" ]
    # Transform encodes or encrypts each event. It has the same fields as Inbound.HTTP.Transform.
    Transform:
      Encoding:
        [ Base64: <boolean> | default = false ]
        [ Compress: <boolean> | default = false ]
      Encryption:
        AES:
          [ Key: <string> | default = "" ]
```

> TIP: Set `SARAMA_DEBUG_LOGGING=yes` to enable debug logging for the IBM/sarama (kafka) library.

### Sharding
```yaml
  Sharding:
    Shards:
      - Name: <string>
        Cutoffs:
          Timezone: <string>
          Windows:
            - <string>
          [ On: <string> | default = "banking-days" ] # banking-days or all-days
        PreUpload:
          GPG: # Optional
            KeyFile: <string>
            Signer:
              KeyFile: <string>
              KeyPassword: <string>
        UploadAgent: <string>
        Mergable:
          # If Conditions is nil files are merged until reaching Nacha's limit of 10,000 lines
          Conditions:
            MaxLines: <integer>
            MaxDollarAmount: <integer>
          FlattenBatches: {} # Specify a non-null object to flatten batches, often not needed
        OutboundFilenameTemplate: <string>
        Audit:
          ID: <string>
          # BucketURI is the audit trail blob storage location.
          # Supported backends include AWS S3, Google Cloud Storage, and local filesystem/NAS via file:// URLs.
          # See https://gocloud.dev/howto/blob/ for provider-specific configuration details.
          # Example: s3://my-bucket?region=us-west-1 OR gcs://my-bucket/ OR file:///mnt/ach-audit
          BucketURI: <string>
          BasePath: <string> # Example: "outgoing"
          GPG:
            KeyFile: <string>
            Signer:
              KeyFile: <string>
              KeyPassword: <string>
        Output:
          Format: <string> # Example nacha, base64, encrypted-bytes
        Notifications:
          Email:
            - ID: <string>
              From: <string>
              To:
                - <string>
              ConnectionURI: <string>
              Template: <string>
              CompanyName: <string>
          PagerDuty:
            - ID: <string>
              ApiKey: <string>
              From: <string>
              ServiceKey: <string>
          Slack:
            - ID: <string>
              WebhookURL: <string>
          Retry:
            Interval: <duration>
            MaxRetries: <integer>
    [ Default: <string> ]
    Mappings:
      - ShardKey: <string>  # Can be random value (UUID, fixed string)
        ShardName: <string> # Maps to Sharding.Shards[_].name
```

### Upload Agents
```yaml
  Upload:
    Agents:
    - ID: <string>
      # Configuration for using a remote File Transfer Protocol server
      # for ACH file uploads.
      FTP:
        Hostname: <host>
        Username: <string>
        [ Password: <secret> ]
        [ CAFile: <filename> ]
        [ DialTimeout: <duration> | default = 10s ]
        # Offer EPSV to be used if the FTP server supports it.
        [ DisabledEPSV: <boolean> | default = false ]
      # Configuration for using a remote SSH File Transfer Protocol server
      # for ACH file uploads
      SFTP:
        Hostname: <host>
        Username: <string>
        [ Password: <secret> ]
        [ ClientPrivateKey: <string> ]
        [ ClientPrivateKeyFile: <filename> ]
        [ HostPublicKey: <filename> ]
        [ DialTimeout: <duration> | default = 10s ]
        [ MaxConnectionsPerFile: <number> | default = 1 ]
        # Sets the maximum size of the payload, measured in bytes.
        # Try lowering this on "failed to send packet header: EOF" errors.
        [ MaxPacketSize: <number> | default = 20480 ]
        [ SkipDirectoryCreation: <boolean> | default = false ]
        # Some SFTP servers need uploaded files to be left alone.
        [ SkipChmodAfterUpload: <boolean> | default = false ]
      Paths:
        # These paths point to directories on the remote FTP/SFTP server.
        # It is recommended to use absolute paths (e.g. /home/user/outbound/)
        # where possible to correctly identify filesystem locations.
        Inbound: <filename>
        Outbound: <filename>
        Reconciliation: <filename>
        Return: <filename>
      Notifications:
        Email:
          - <string>
        PagerDuty:
          - <string>
        Slack:
          - <string>
      AllowedIPs: <string>
    Merging:
      # Directory is the local directory for the files that wait for a cutoff. It is used
      # when Storage.Filesystem.Directory is not set. When neither is set, ACHGateway uses
      # "storage" in its working directory.
      # In a container, put this directory on a volume (for example /data/storage/).
      # Files that are in a directory inside the container are lost when it is recreated.
      [ Directory: <string> | default = "storage" ]
      Storage:
        Filesystem:
          [ Directory: <string> | default = "" ] # Overrides Merging.Directory
        Encryption:
          AES:
            [ Base64Key: <string> | default = "" ]
          Encoding: <string> # Example: base64
      # Cleanup removes old directories from the storage directory after the retention
      # period. It checks for the cache entry in uploaded/, not for a successful upload.
      # It can delete a directory with files that failed to upload. Before you
      # enable it, compare the FileUploaded events with the directories on a
      # schedule, and keep the cleanup disabled if you cannot recover failed
      # files before the retention period ends. See /ops/cleanup/
      Cleanup:
        [ Enabled: <boolean> | default = false ]
        RetentionDuration: <duration> # Required when Enabled is true. Example: 24h
        CheckInterval: <duration>     # Required when Enabled is true. Must not be longer than RetentionDuration.
    Retry:
      Interval: <duration>
      MaxRetries: <integer>
    DefaultAgentID: <string>
```

### Error Alerting
```yaml
  Errors:
    PagerDuty:
      ApiKey: <string>
      RoutingKey: <string>
    Slack:
      AccessToken: <string>
      ChannelID: <string>
      [ WebhookURL: <string> ] # Alternative to AccessToken and ChannelID
    Mock:
      Enabled: <boolean>
```
