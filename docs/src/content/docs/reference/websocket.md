---
title: WebSocket events
description: The live event stream the UI subscribes to.
---

Connect to `/ws/{slug}` to receive an endpoint's events as they happen. The UI uses this for its live view; you can use it to build your own tooling.

```js
const ws = new WebSocket('wss://hooks.example.com/ws/acid-fable-gully');
ws.onmessage = (e) => {
  const { type, data } = JSON.parse(e.data);
  if (type === 'request') console.log(data.method, data.path, data.body);
};
```

When `AUTH_TOKEN` is set, pass it as a subprotocol, since browsers can't set headers on WebSockets:

```js
new WebSocket(url, [`auth.${token}`]);
```

A [password-protected endpoint](../../guides/password-protection/) also needs its access key, as the subprotocol `key.<access key>`. Without it the upgrade is refused with `403`. Offer both when both apply; the server selects one:

```js
new WebSocket(url, [`auth.${token}`, `key.${accessKey}`]);
```

The server pings every 30 seconds. Up to `MAX_SUBSCRIBERS_PER_SLUG` clients (default 50) may connect per endpoint; beyond that, connections are closed with status `1013` (try again later).

## Messages from the server

Every message is `{"type": "...", "data": {...}}`.

| `type` | Sent when | `data` |
|---|---|---|
| `request` | A request is captured | The captured request, in the same shape as the [REST API](../api/#get-a-request), without the headers the hosting platform added ([`HIDE_HEADERS`](../configuration/)) |
| `response_info` | The response to the sender is decided | `request_id`, `status`, `headers`, `body`, `content_type`, `source` |
| `forward_result` | A server-side forward finishes | `request_id`, `url`, `status_code`, `ok`, `latency_ms`, `error`, `response_body`, `response_headers`, `content_type`, `resigned`, `resign_error` |
| `response_needed` | A browser-mode endpoint with a response handler, or with sync forwarding, needs the tab to decide the response | `request_id`, `request` |

Both are also stored with server-mode requests and returned by [`GET /api/requests/{reqId}`](../api/), so a page opened later, or connected to a different server instance, still shows them.

`source` in `response_info` is one of `default`, `handler`, `forward_passthrough` or `signature` (rejected by signature enforcement).

On a password-protected endpoint the same messages carry sealed data instead: a `request` is `{"id", "endpoint_id", "size", "created_at", "sealed"}` as in the [REST API](../api/#password-protected-endpoints), `response_needed` carries such a request, and `response_info` and `forward_result` are `{"request_id", "sealed"}`. Open `sealed` to get the usual fields.

Browser-mode endpoints buffer recent `request` messages in memory, so a client that reconnects within `RING_BUFFER_TTL_SECONDS` first receives what it missed.

## Messages to the server

Reply to `response_needed` within 10 seconds with:

```json
{
  "type": "response_result",
  "data": {
    "request_id": "…",
    "status": 200,
    "headers": { "X-Example": "1" },
    "body": "ok",
    "content_type": "text/plain",
    "source": "handler"
  }
}
```

`source` says what decided the reply and is echoed in the matching `response_info`: `handler` (a reply script, the default when omitted), `forward_passthrough` (the forward target's reply, relayed as-is) or `default`. If no reply arrives in time, the sender gets the default `202` response. Other message types are ignored. Messages larger than 1 MB close the connection.
