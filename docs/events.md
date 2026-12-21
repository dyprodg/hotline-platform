# Event contract

The simulator emits Amazon EventBridge events in the shape Genesys Cloud
uses for its EventBridge integration. The machine-readable contract is the
JSON Schema in
[`internal/genesys/schemas/genesys-eventbridge.json`](../internal/genesys/schemas/genesys-eventbridge.json);
`hotline-sim schema` prints it and `hotline-sim check` validates a stream.

> The topic names come from the public Genesys documentation of Analytics
> Detail Events and user topics. Field names in `eventBody` are modelled on
> that documentation and have **not** been verified against a live Genesys
> org. Treat this contract as the project's own, compatible in spirit.

## Envelope

```json
{
  "version": "0",
  "id": "3ef702a1-1b6a-4652-9805-27082b055aa3",
  "detail-type": "v2.detail.events.conversation.<conversationId>.acd.end",
  "source": "aws.partner/genesys.com/cloud/<orgId>/hotline-sim",
  "account": "000000000000",
  "time": "2026-01-05T08:14:03Z",
  "region": "eu-central-2",
  "resources": [],
  "detail": {
    "topicName": "v2.detail.events.conversation.<conversationId>.acd.end",
    "version": "2",
    "eventBody": { "...": "topic specific" },
    "metadata": { "CorrelationId": "..." },
    "timestamp": "2026-01-05T08:14:03.418Z"
  }
}
```

`detail-type` carries the concrete topic, so EventBridge rules match with a
prefix or suffix pattern on `detail-type`.

## Topics

| Topic pattern | When | Key fields |
| --- | --- | --- |
| `…conversation.{id}.customer.start` | Contact arrives | mediaType, ani, dnis |
| `…conversation.{id}.flow.start` | Voice contact enters the IVR | flowId, flowName |
| `…conversation.{id}.flow.outcome` | IVR solved it or not | flowOutcomeValue: SUCCESS, FAILURE |
| `…conversation.{id}.flow.end` | Contact leaves the IVR | exitReason: TRANSFER, DISCONNECT |
| `…conversation.{id}.acd.start` | Contact enters a queue | queueId, routingPriority |
| `…conversation.{id}.acd.end` | Contact leaves a queue | acdOutcome: ANSWERED, ABANDON, FLOWOUT, DISCONNECT; connectedDurationMs = wait |
| `…conversation.{id}.user.start` | Agent is alerted | userId, queueId |
| `…conversation.{id}.user.end` | Agent leg ends | disconnectType, alerting, interacting (incl. hold), held, connected durations |
| `…conversation.{id}.acw` | Agent finishes wrap-up | wrapupCode, afterCallWorkDurationMs |
| `…conversation.{id}.customer.end` | Contact ends | disconnectType, connectedDurationMs |
| `…conversation.{id}.attributes` | After the contact ends | intent, segment, language, customerId, resolved, csat, repeatOf, … |
| `v2.users.{id}.routingStatus` | Agent routing state changes | OFF_QUEUE, IDLE, INTERACTING |
| `v2.users.{id}.activity` | Agent presence changes | ON_QUEUE, BREAK, MEAL, OFFLINE; activeQueueIds |

`…` stands for `v2.detail.events`.

## Guarantees and non-guarantees

- Events of one run are emitted in simulated time order.
- Every conversation that starts also ends; every queue visit and agent leg
  is closed. Contacts still queued when a scenario ends are closed with
  `acdOutcome: DISCONNECT` and `disconnectType: system`.
- Consumers must still expect duplicates and reordering, as with real
  EventBridge delivery (at least once). The ingest stage deduplicates by
  envelope `id`.

## Changing the contract

1. Change the mapper and the schema in the same pull request.
2. `TestEveryEmittedEventMatchesTheContract` runs a full scenario and
   validates every event; it also fails if a topic is never produced.
3. Additive, optional fields are compatible. Removing or renaming a field
   needs a new `detail.version` and a migration note here.
