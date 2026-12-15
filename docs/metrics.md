---
layout: page
title: Prometheus Metrics
hide_hero: true
show_sidebar: false
menubar: docs-menu
---

# Prometheus Metrics

ACHGateway emits Prometheus metrics on the admin HTTP server at `/metrics`. Typically [Alertmanager](https://github.com/prometheus/alertmanager) is set up to aggregate the metrics and alert teams.

There is a [`GET :9494/metrics` endpoint](https://github.com/moov-io/base/tree/master/admin#endpoints) that serves all Prometheus metrics produced. A counter that has no value yet can be absent from the output until the first event happens. The Go runtime and process metrics (`go_*`, `process_*`) are served on the same endpoint.

### Database

When a MySQL database is configured, [moov-io/base](https://github.com/moov-io/base/tree/master/database) adds these metrics:

- `mysql_connections`: How many MySQL connections and what status they're in.
- `mysql_connections_counters`: Counters for waits on connections and for closed connections.

### ODFI Files

- `correction_codes_processed`: Counter of correction (COR/NOC) files processed
- `files_downloaded`: Counter of files downloaded from a remote server
- `prenote_entries_processed`: Counter of prenote EntryDetail records processed
- `return_entries_processed`: Counter of return EntryDetail records processed
- `credit_reconciliation_files_processed`: Counter of credit reconciliation files encountered
- `inbound_processing_errors`: Counter of errors encountered when downloading or processing inbound files

## Incoming Files

- `incoming_http_files`: Counter of ACH files submitted through the http interface
- `incoming_stream_files`: Counter of ACH files received through stream interface
- `http_file_processing_errors`: Counter of http submitted ACH files that failed processing
- `stream_file_processing_errors`: Counter of stream submitted ACH files that failed processing

## Outbound Files

- `pending_files`: Counter of ACH files waiting to be uploaded
- `files_missing_shard_aggregators`: Counter of ACH files unable to be matched with a shard aggregator
- `ach_uploaded_files`: Counter of ACH files uploaded through the pipeline to the ODFI
- `ach_upload_errors`: Counter of errors encountered when attempting ACH files upload
- `ach_unmapped_input_files`: Counter of isolated input ACH files that failed entry-to-upload mapping (no `FileUploaded` event)

## Audit Trail

- `audittrail_uploaded_files`: Counter of ACH files uploaded to audit trail storage
- `audittrail_upload_errors`: Counter of errors encountered when attempting to upload ACH files to audit trail storage

## File Cleanup

These metrics are produced when [file cleanup](../ops/cleanup/) is enabled.

- `achgateway_cleanup_runs_total`: Total number of cleanup runs executed
- `achgateway_cleanup_directories_deleted_total`: Total number of directories deleted by cleanup
- `achgateway_cleanup_errors_total`: Total number of errors during cleanup

## Remote File Servers

- `sftp_agent_up`: Status of SFTP agent connection (from [moov-io/go-sftp](https://github.com/moov-io/go-sftp)). It appears after the first SFTP connection.
- `sftp_connection_retries`: Counter of SFTP connection retry attempts (from moov-io/go-sftp). It appears after the first retry.

These metrics have a `hostname` label. ACHGateway also defines `ftp_agent_up`, but it does not set a value during uploads, so it does not appear for FTP agents.
