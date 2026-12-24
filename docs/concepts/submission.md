---
layout: page
title: Submitting Files
hide_hero: true
show_sidebar: false
menubar: docs-menu
---

# File Submission

ACH is a fixed-width file format used to debit or credit bank accounts. Often businesses will use this payment method to collect or distribute funds to their customers/users. The main record within an ACH file to accomplish this [EntryDetail records are created](https://moov-io.github.io/ach/file-structure/#entry-detail-record) to specify the amount, account, and description. For more details refer to Gusto's developer-focused series: [How ACH Works: A Developer Perspective, Part 1](https://engineering.gusto.com/how-ach-works-a-developer-perspective-part-1-339d3e7bea1), [Part 2](https://engineering.gusto.com/how-ach-works-a-developer-perspective-part-2-7a890638c4dd), and [Part 3](https://engineering.gusto.com/how-ach-works-a-developer-perspective-part-3-cd98728cf31f).

ACHGateway does not cover the business rules or Nacha requirements of creating ACH files. ACHGateway does allow files to be submitted and queued for their eventual delivery to the Federal Reserve. There are "cutoff windows" throughout a banking day to flush files from ODFI's to RDFI's (receiving financial institutions).

<a href="../../images/OSS_File_Submission.png"><img src="../../images/OSS_File_Submission.png" /></a>

## Implementation

There are two main methods for submitting files to ACHGateway: HTTP or stream. Files can also be canceled. Each file needs to have a `shardKey` and `fileID`. Refer to [our guide on sharding](../shards/) for more context.

- `shardKey`: This is a many-to-one identifier used for assigning the shard.
- `fileID`: A unique identifier for this file. It must be a file name. It must not be empty, and it must not contain `/`, `\`, `..`, or a NUL byte.

### HTTP

ACHGateway has an endpoint for submitting a file to be queued. Refer to the [endpoint docs](https://moov-io.github.io/achgateway/api/#post-/shards/-shardKey-/files/-fileID-) for more details.

```
POST /shards/{shardKey}/files/{fileID}
```

- Content-Type: `text/plain` (default)
   - Body: Nacha format
- Content-Type: `application/json`
   - Body: moov-io/ach JSON format

The request body may be a [Nacha formatted](https://github.com/moov-io/ach/blob/master/test/testdata/ppd-debit.ach) file or the [moov-io/ach JSON representation](https://github.com/moov-io/ach/blob/master/test/testdata/ppd-valid.json). The incoming file must pass Nacha validation rules enforced by the moov-io/ach library.

A successful HTTP response is JSON and includes the predicted next automated cutoff when it can be computed:

```
{
  "id": "uuid",
  "shardKey": "uuid",
  "error": "",
  "nextCutoff": "2025-01-07T16:15:00-05:00",
  "acceptedAt": "2025-01-07T18:37:00Z"
}
```

`nextCutoff` is optional. Existing clients that only read `id`, `shardKey`, and `error` can ignore the new fields. The timestamp is the next configured window for that shard after the file is accepted, using `Cutoffs.On` (`banking-days` by default, or `all-days`). Weekends never have an automated cutoff. A later [manual trigger](../../ops/cutoffs/#manual-triggers) can still upload the file earlier.

### Stream

ACHGateway can accept files over a "stream" implementation supported by `gocloud.dev/pubsub`. The most common implementation is Kafka and the event format is JSON described by the [`models` package provided with ACHGateway](https://pkg.go.dev/github.com/moov-io/achgateway/pkg/models).

Every message on the stream must be wrapped in an event envelope with a `type` and an `event`. Submit a `QueueACHFile` event:

```
{
  "type": "QueueACHFile",
  "event": {
    "id": "uuid",
    "shardKey": "uuid",
    "file": {
      ...
    }
  }
}
```

The `file` field is the [moov-io/ach JSON representation](https://github.com/moov-io/ach/blob/master/test/testdata/ppd-valid.json) of the file.

#### Notes

A message without a `type`, or with a `type` that ACHGateway does not know, is not queued. ACHGateway writes an error log that names the problem:

- `missing event type`: the `type` field is not in the message. This often means the file fields were sent without the event envelope.
- `unknown event type "<type>"`: check the spelling of the `type` value.

Kafka topics need to be created outside of ACHGateway. Consider your needs around partitions, retention, and checkpointing when creating topics.

Make sure to understand the implications of enabling/disabling consumer groups with your kafka subscription and multiple instances of ACHGateway.

## Encryption

Both submission implementations can accepted encoded and encrypted files. This is often required to meet compliance rules. Refer to the [`compliance` package provided with ACHGateway](https://pkg.go.dev/github.com/moov-io/achgateway/pkg/compliance) for protecting files prior to submission.

**Example**: Specify the [`Transform` config section](../../config/#inbound)

## Upload Receipt

After pending files are uploaded to the remote server a `FileUploaded` event is emitted.

```
{
    "fileID": "uuid",
    "shardKey": "uuid",
    "filename": "BANK_ACH_UPLOAD_20220601_123051.ach",
    "uploadedAt": "timestamp"
}
```

# Canceling Files

### HTTP

Make an HTTP request to cancel the file. This request can be made before the file is submitted to ACHGateway. Refer to the [endpoint docs](https://moov-io.github.io/achgateway/api/#delete-/shards/-shardKey-/files/-fileID-) for more details.

```
DELETE /shards/{shardKey}/files/{fileID}
```

The response is JSON. `successful` is `true` when ACHGateway canceled a pending file. It is `false` when no pending file was found, or when no result arrives within 10 seconds. The `reason` field is described in the Stream section below.

The first cancel request for a file ID that ACHGateway does not know returns `200` with `"successful": false`. ACHGateway still records the cancellation, so a second request for the same ID returns `"successful": true`. If a file with the same ID is submitted to the same shard before the next cutoff of that shard, it is canceled and is not uploaded.

```
{
  "id": "uuid",
  "shardKey": "uuid",
  "successful": true
}
```

### Stream

Publish a [`CancelACHFile`](https://pkg.go.dev/github.com/moov-io/achgateway/pkg/models#CancelACHFile) event to cancel a submitted file. The canceling can arrive before the `QueueACHFile` event and will still cancel the file. Use the same event envelope as for `QueueACHFile`:

```
{
  "type": "CancelACHFile",
  "event": {
    "id": "uuid",
    "shardKey": "uuid"
  }
}
```

ACHGateway emits a [`FileCancellationResponse`](https://pkg.go.dev/github.com/moov-io/achgateway/pkg/models#FileCancellationResponse) event when `CancelACHFile` has a `fileID` and `shardKey`. `successful` is `false` when the file could not be canceled: no pending file was found (already uploaded, or not received yet), no aggregator exists for the `shardKey`, or recording or applying the cancellation failed. When no pending file was found, `reason` says why:

- `already_processed`: a files record exists for this ID, but this instance has no pending file (merged, uploaded, or accepted on another instance).
- `not_received`: no files record exists for this ID.

`reason` is omitted when ACHGateway cannot classify the failure (no files database, lookup error, no aggregator, or recording/apply errors). The HTTP cancel response includes `reason` as well. Requests missing identifiers emit nothing.

# Additional Notes

- Refer to the [merging operations](../../ops/merging/) page for more details on pending file storage.
