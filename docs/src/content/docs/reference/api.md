---
title: REST API
description: Manage endpoints and captured requests over HTTP.
---

The UI is built on this API, so anything it does you can script, with `curl`, the [command line](../cli/) or [`testhooks mcp`](../../guides/mcp/). All bodies are JSON. When [`AUTH_TOKEN`](../configuration/#security) is set, send `Authorization: Bearer <token>`.

Errors look like `{"error": "endpoint not found"}`. A missing record is `404`; a database failure is `500`; a [read-only token](../../deployment/production/#a-read-only-token) on a write is `403`, as is a call about a [password-protected endpoint](#password-protected-endpoints) without its access key.

Every Testhooks also serves this API as an [OpenAPI 3.1 document](https://github.com/sarathsp06/testhooks/blob/main/internal/handler/openapi.json) at `GET /api/openapi.json`, without a token, for client generators and agents.

## Endpoints

### Create an endpoint

`POST /api/endpoints`

```bash
curl -X POST http://localhost:8080/api/endpoints \
  -H 'Content-Type: application/json' \
  -d '{"name":"stripe test","slug_name":"stripe","mode":"server"}'
```

| Field | | |
|---|---|---|
| `name` | optional | A label, up to 255 characters. Doesn't change the URL |
| `slug_name` | optional | Start of the URL: up to 20 lowercase letters, numbers and single dashes, no dash at the start or end. Uppercase is lowercased |
| `mode` | optional | `server` (default) or `browser` |
| `config` | optional | See [endpoint config](#endpoint-config) |

Returns `201` with the endpoint:

```json
{
  "id": "251982e0-021a-4b2e-a8fd-50e505e0bd37",
  "slug": "stripe-acid-fable-gully",
  "name": "stripe test",
  "mode": "server",
  "created_at": "2026-10-16T23:03:47.672606Z",
  "config": {}
}
```

The webhook URL is `/h/<slug>`. The slug is `slug_name` followed by three random short words, or just the three words without a `slug_name`, so two endpoints never clash and a slug never collides with a page of the app. The words come from the [EFF short word list](https://www.eff.org/dice). They make the URL easy to read, not secret: anyone who has it can send to it. Endpoints created before readable slugs keep their 8-character slugs.

A `slug_name` that isn't allowed gets `400` with `{"error": "Use up to 20 lowercase letters, numbers and single dashes, with no dash at the start or end."}`. In the rare case that every slug tried is already taken, the response is `409`; send the request again.

An optional `X-Client-ID` header tags the endpoint so `GET /api/endpoints` with the same header lists only that client's endpoints. It's a convenience for the UI, not access control.

### List endpoints

`GET /api/endpoints?limit=50&offset=0`

Returns `{"endpoints": [...], "limit": 50, "offset": 0}`. `limit` is at most 200.

### Get an endpoint

`GET /api/endpoints/{id}` or `GET /api/slug/{slug}`

### Update an endpoint

`PATCH /api/endpoints/{id}`

```bash
curl -X PATCH http://localhost:8080/api/endpoints/<id> \
  -H 'Content-Type: application/json' \
  -d '{"mode":"browser"}'
```

Send any of `name`, `slug_name`, `mode` and `config`. Fields you leave out are unchanged, but `config` is replaced as a whole: include every setting you want to keep.

#### Change the URL

Sending `slug_name` gives the endpoint a new slug: that name followed by three new random words, or only the words when `slug_name` is `""`. The words change even when the name is the same.

```bash
curl -X PATCH http://localhost:8080/api/endpoints/<id> \
  -H 'Content-Type: application/json' \
  -d '{"slug_name":"orders"}'
```

The old URL stops working at once: senders still using it get `404` until you update them. Captured requests, settings and the endpoint `id` stay the same. The response has the new `slug`; the same `400` and `409` as creating apply.

### Delete an endpoint

`DELETE /api/endpoints/{id}` deletes the endpoint and all its requests. Returns `204`.

## Requests

### List requests

`GET /api/endpoints/{id}/requests?limit=50&offset=0`

Returns `{"requests": [...], "total": 123, "limit": 50, "offset": 0}`, newest first. `limit` is at most 200.

#### Wait for the next request

A script or an agent that has handed out a capture URL and is waiting for the provider to send something doesn't have to poll:

`GET /api/endpoints/{id}/requests?after=<request id>&wait=30`

| Parameter | |
|---|---|
| `after` | The id of the last request you have seen. Only requests that arrived after it are returned; `total` still counts them all. A request captured in the same instant is included, so you may see one twice but never miss one. An id that no longer exists (deleted or pruned) is `404` with an `error` saying to call again without `after`; one from another endpoint is `400` |
| `wait` | Seconds to hold the call open, up to 60, until a request newer than `after` arrives. Without `after`, any request counts, so an endpoint that already has requests answers at once. When the time is up the reply is a normal `200` with an empty list; call again to keep waiting |

```bash
curl "http://localhost:8080/api/endpoints/<id>/requests?after=299e2e41-2c91-4baf-bc2d-9e38034667fe&wait=30"
```

In browser mode the request isn't stored, so it is taken from the live event instead and is the same as what the tab receives. Requests from the last few minutes that no tab has fetched count as already there and are returned at once, so pass `after` to wait for a newer one. [`testhooks mcp`](../../guides/mcp/) uses this for its `wait_for_request` tool.

### Get a request

`GET /api/requests/{reqId}`

```json
{
  "id": "299e2e41-2c91-4baf-bc2d-9e38034667fe",
  "endpoint_id": "251982e0-021a-4b2e-a8fd-50e505e0bd37",
  "method": "POST",
  "path": "/",
  "headers": { "Content-Type": ["application/json"] },
  "query": { "debug": ["1"] },
  "body": "{\"hello\":\"world\"}",
  "body_encoding": "text",
  "body_json": {"hello": "world"},
  "content_type": "application/json",
  "ip": "203.0.113.7",
  "size": 17,
  "created_at": "2026-10-16T23:04:01.12Z",
  "signature": { "status": "verified", "scheme": "v1", "webhook_id": "msg_123" },
  "forward_result": {
    "request_id": "299e2e41-2c91-4baf-bc2d-9e38034667fe",
    "url": "https://example.com/hook",
    "status_code": 202,
    "ok": true,
    "latency_ms": 84,
    "response_body": "{\"received\":true}",
    "response_headers": { "Content-Type": "application/json" },
    "content_type": "application/json",
    "resigned": true
  },
  "response_info": {
    "request_id": "299e2e41-2c91-4baf-bc2d-9e38034667fe",
    "status": 200,
    "body": "{\"status\":\"ok\",\"id\":\"299e2e41-2c91-4baf-bc2d-9e38034667fe\"}",
    "content_type": "application/json",
    "source": "default"
  }
}
```

- `body` is plain text when it looks like text (`body_encoding: "text"`), otherwise base64 (`body_encoding: "base64"`). When the body is a JSON object or array, `body_json` holds it parsed, so you don't decode the string again.
- `signature` appears only when [signature verification](../../guides/signatures/) is configured.
- `headers` leaves out headers the hosting platform added ([`HIDE_HEADERS`](../configuration/)); `hidden_headers` counts them. Add `?include_hidden=true` to `GET /api/requests/{reqId}` or `GET /api/endpoints/{id}/requests` to get them too.
- `forward_result` is the forward target's reply and `response_info` the response sent back to the caller, in the same shape as the [`forward_result` and `response_info` WebSocket messages](../websocket/). They're stored for server-mode requests (and browser-mode ones with `persist_requests`). An async forward fills in `forward_result` when it finishes, so it can be missing just after capture. While it runs, `forward_result` holds only `url` and `in_progress: true`; if that is still there a minute after `created_at`, the server stopped before the forward finished. Bodies longer than [`MAX_STORED_RESPONSE_SIZE`](../configuration/) are cut, with `response_body_truncated` or `body_truncated` set. With `signature.resign` on, `forward_result.resigned` is `true` when the forward carried a fresh signature, and `resign_error` says why it didn't.

### Re-sign a forwarded body

`POST /api/endpoints/{id}/resign`

Returns fresh [Standard Webhooks headers](../../guides/signatures/#re-sign-after-a-transform) for a body you are about to forward, signed with the endpoint's stored secret. Browser mode uses it, since the tab forwards but never sees the secret. The endpoint must have `signature.resign` on.

```bash
curl -X POST http://localhost:8080/api/endpoints/<id>/resign \
  -H 'Content-Type: application/json' \
  -d '{
    "request": {
      "id": "299e2e41-2c91-4baf-bc2d-9e38034667fe",
      "headers": {"webhook-id": ["msg_123"], "webhook-timestamp": ["1790000000"], "webhook-signature": ["v1,..."]},
      "body": "{\"hello\":\"world\"}",
      "body_encoding": "text"
    },
    "body": "{\"hello\":\"world\",\"transformed\":true}"
  }'
```

| Field | |
|---|---|
| `request` | The request as captured: `headers`, `body` and `body_encoding` as the API returns them. `id` names the message ID (`msg_<id>`) when the headers have none |
| `body` | The body to sign, as it will be sent |

`request` must carry a `v1` signature made with the endpoint's secret, with a timestamp within 5 minutes of now, so this can't sign a body nobody signed. Returns:

```json
{ "headers": { "webhook-id": "msg_123", "webhook-timestamp": "1790000123", "webhook-signature": "v1,..." } }
```

Replace the request's three signature headers with these. They use the endpoint's [header names](#endpoint-config) (`signature.id_header` and the others), `webhook-*` by default. `422` with an `error` when `request` doesn't verify; `400` when re-signing is off.

### Try a script on a request

`POST /api/endpoints/{id}/preview`

Runs a transform and a reply script on a request and reports what would be forwarded and what the sender would get. Nothing is sent and nothing is saved: it's the API form of the editor's live preview, so a script can be checked before `PATCH` saves it.

```bash
curl -X POST http://localhost:8080/api/endpoints/<id>/preview \
  -H 'Content-Type: application/json' \
  -d '{
    "request_id": "299e2e41-2c91-4baf-bc2d-9e38034667fe",
    "transform": "function transform(req) { delete req.json.internal_id; return req; }",
    "reply": "function handler(req) { return { status: 201, body: \"ok\" }; }"
  }'
```

| Field | | |
|---|---|---|
| `request_id` | one of the two | A captured request of this endpoint to try the scripts on |
| `request` | one of the two | A request to try instead: `method`, `path`, `headers`, `query`, `body`, `body_encoding` and `content_type`, as the API returns them |
| `transform` | optional | A [transform](../../guides/scripts/#transforms) script. Left out, the endpoint's saved transform runs when it would on a real request; `""` runs none |
| `reply` | optional | A [reply](../../guides/scripts/#custom-responses) script, same rules |
| `forward_response` | optional | Stands in for a sync forward target's reply (`status`, `headers`, `body`, `content_type`), which the reply script sees as `req.forward_response` and which the sender gets when there is no reply script |

Returns `200`:

```json
{
  "input": { "method": "POST", "path": "/", "headers": {...}, "query": {...}, "body": "...", "content_type": "application/json" },
  "transform": { "forwarded": { "method": "POST", "path": "/", "headers": {...}, "body": "...", "content_type": "application/json" }, "dropped": false },
  "reply": { "status": 201, "headers": {}, "body": "ok", "content_type": "text/plain", "source": "handler" }
}
```

- `input` is the `req` the scripts received, without [hidden headers](../configuration/).
- `transform` is `null` when no transform ran. `forwarded` is the request after it; `null` with `dropped: true` when the script skipped the request, or with `error` when it threw. Either way the sender gets the default reply, as on a real request.
- `reply.source` is `handler`, `forward_passthrough` or `default`, as in the [`response_info` event](../websocket/). A reply script that threw leaves `source: "default"` and sets `error`.

A missing request is `404`; one from another endpoint, or neither `request_id` nor `request`, is `400`. A server that can't run scripts answers `503`.

### Get a type for a body

Testhooks guesses a type for what a provider sends, from one captured request or from several merged, and writes it in TypeScript, Zod, JSON Schema, Go or Pydantic. It is the same guess the UI's **Copy as type** button makes, from the same code, so an agent, a script and a person get the same answer.

```bash
curl "http://localhost:8080/api/requests/<reqId>/types?lang=go"
curl "http://localhost:8080/api/endpoints/<id>/types?lang=zod&last=20"
```

| Route | |
|---|---|
| `GET /api/requests/{reqId}/types` | A type for that request's JSON body |
| `GET /api/endpoints/{id}/types` | One type from the endpoint's last `last` requests (default 20, up to 200) merged: a field only some deliveries carry comes out optional, which one request can't tell you. One type is one event: only requests carrying the newest request's event (its `type`, `event`, `event_type`, `action` or `topic` field) are merged, so a `customer.created` never leaks into `InvoicePaidPayload`; when the newest has no event field, every JSON body is. Requests whose body isn't JSON are skipped. `404` when none has a JSON body yet |
| `POST /api/types` | A type for a body you already hold, as `{"body": "..."}` or `{"bodies": ["...", ...]}` (up to 200). For browser-mode requests, which the server never stores. Runs no script and stores nothing, so a [read-only token](../../deployment/production/#a-read-only-token) may call it |

| Parameter | | |
|---|---|---|
| `lang` | optional | `typescript` (default), `zod`, `jsonschema`, `go` or `pydantic`. `ts`, `schema`, `golang` and `py` work too |
| `name` | optional | The type's name: letters, digits and underscores, not starting with a digit, or `400`. Words that are keywords in a language are escaped there. Default: the body's `type`, `event`, `event_type`, `action` or `topic` field as a name, so `invoice.paid` gives `InvoicePaidPayload`; `WebhookPayload` when there is none |

Returns `200`:

```json
{
  "lang": "go",
  "name": "InvoicePaidPayload",
  "from": 1,
  "code": "// Inferred from one request, best effort.\ntype InvoicePaidPayload struct {\n\tType string `json:\"type\"`\n\t...\n}\n"
}
```

`from` is how many bodies the type came from. The code starts with a note saying so: it is a guess from the bodies seen, a starting point to edit, not the provider's schema. A body that isn't JSON is `422`.

### Delete requests

- `DELETE /api/requests/{reqId}` deletes one request.
- `DELETE /api/endpoints/{id}/requests` deletes all of an endpoint's requests.

## Limits

### Read the storage limits

`GET /api/limits`

```json
{
  "max_requests_per_endpoint": 500,
  "max_endpoint_storage_bytes": 10485760,
  "max_body_size": 524288,
  "upgrade_note": "A paid plan would keep 10,000 requests for 30 days.",
  "forward_private_addresses": false
}
```

The three numbers are the server's [`MAX_REQUESTS_PER_ENDPOINT`, `MAX_ENDPOINT_STORAGE_BYTES` and `MAX_BODY_SIZE`](../configuration/#storage). The UI shows them next to the stored request count. `upgrade_note` appears only when [`UPGRADE_NOTE`](../configuration/#storage) is set. `forward_private_addresses` is `true` when [`ALLOW_PRIVATE_FORWARD_TARGETS`](../configuration/#security) lets server-side forwarding reach private and loopback addresses.

### Say you would pay for more

`POST /api/upgrade-interest`

```bash
curl -X POST http://localhost:8080/api/upgrade-interest \
  -H 'Content-Type: application/json' \
  -H 'X-Client-ID: my-browser' \
  -d '{"endpoint_id":"251982e0-021a-4b2e-a8fd-50e505e0bd37"}'
```

This is the "I'd pay for that" button. `endpoint_id` is optional and records where the click happened. One `X-Client-ID` counts once however often it is sent; a call without one counts once per call. Returns `{"count": 3}`, the number of people who have asked so far. With PostgreSQL the rows are in the `upgrade_interest` table; with in-memory storage they live in the snapshot file.

## Endpoint config

| Field | | |
|---|---|---|
| `forward_url` | string | [Forward](../../guides/forwarding/) target |
| `forward_mode` | `async` \| `sync` | Defaults to `async`. With `sync` the sender gets the forward target's reply; in browser mode that is your local app's reply, relayed by the tab |
| `wasm_script` | string | Server-side JavaScript [transform](../../guides/scripts/) |
| `transform_language` | `javascript` | Language of the transform. Older `lua` and `jsonnet` scripts are kept but not run |
| `custom_response.enabled` | bool | Turn the response handler on |
| `custom_response.script` | string | Response handler script |
| `custom_response.language` | `javascript` | Language of the handler. Older `lua` and `jsonnet` scripts are kept but not run |
| `persist_requests` | bool | Store browser-mode requests in the database too |
| `signature.secret` | string | HMAC secret for [signature verification](../../guides/signatures/). Write-only: omit it to keep the stored secret, send `""` to remove it. Never returned |
| `signature.secret_set` | bool | Returned instead of the secret when one is stored. Ignored on input |
| `signature.public_key` | string | Hex Ed25519 public key |
| `signature.enforce` | bool | Reject invalid signatures with `401` |
| `signature.resign` | bool | [Sign forwarded requests again](../../guides/signatures/#re-sign-after-a-transform) with the secret, after the transform. Only requests the secret signed are re-signed. Needs `signature.secret`; saving it without one is `400` |
| `signature.id_header` | string | Header that holds the message ID, for [senders with their own header names](../../guides/signatures/#senders-with-their-own-header-names) such as Svix's `svix-id`. Default `webhook-id` |
| `signature.timestamp_header` | string | Header that holds the timestamp. Default `webhook-timestamp` |
| `signature.signature_header` | string | Header that holds the signatures. Default `webhook-signature`. The three names must be valid header names and differ from each other, or saving is `400`. Re-signing writes the same three |
| `protection` | object | Set on create to make the endpoint [password-protected](#password-protected-endpoints). Can't be added, changed or removed later: an update keeps the stored one and ignores what it is sent |

## Password-protected endpoints

A [password-protected endpoint](../../guides/password-protection/) stores and streams its requests encrypted, and answers only callers who send its access key in the `X-Testhooks-Key` header. All the key work is done by the client; the server never sees the password or the private key. The browser does it with WebCrypto in [`web/src/lib/protect.ts`](https://github.com/sarathsp06/testhooks/blob/main/web/src/lib/protect.ts), and Go clients can use [`internal/protect`](https://github.com/sarathsp06/testhooks/blob/main/internal/protect/protect.go).

### Create one

Make a P-256 key pair and a random salt of 16 bytes or more. Derive 64 bytes with PBKDF2-HMAC-SHA256 from the password, the salt and the iteration count. The first 32 bytes are an AES-256-GCM key that wraps the private key. The last 32 are the access key. Then send `config.protection`:

| Field | | |
|---|---|---|
| `public_key` | string | The public key, uncompressed (65 bytes), base64 |
| `salt` | string | The salt, base64 |
| `iterations` | number | PBKDF2 iterations, 100,000 to 10,000,000. The UI uses 600,000 |
| `wrapped_key` | string | base64 of a 12-byte nonce followed by the AES-GCM encryption of the PKCS#8 private key |
| `key` | string | The access key, 64 hex characters. Write-only: the server keeps only its SHA-256 hash |

A field that doesn't fit is `400`, with the field named in the error.

### Unlock one

Without the access key, `GET /api/endpoints/{id}`, `GET /api/slug/{slug}` and `GET /api/endpoints` show a protected endpoint with only what is needed to ask for the password:

```json
"config": {"protection": {"version": 1, "salt": "XfCW/He05JOaC1xDbQ7epg==", "iterations": 600000}}
```

Derive the keys from the password, then fetch the endpoint again with `X-Testhooks-Key: <access key>`. With the right key you get the whole config, including `protection.public_key` and `protection.wrapped_key`; with a wrong one you get the short form again. Unwrap the private key with the first 32 derived bytes.

Every other call about the endpoint or its requests is `403` with `{"error": "this endpoint is password-protected: …", "protected": true}` without the key.

### Read its requests

Requests come back sealed:

```json
{
  "id": "TH7ZWO3BAASRRYYB3XA7SV5B6W",
  "endpoint_id": "GVVSBX3XBDCH2MTOM62VCIVZLB",
  "size": 44,
  "created_at": "2026-12-12T08:22:38Z",
  "sealed": "AQS4…",
  "response_info": {"sealed": "AQRm…"},
  "forward_result": {"sealed": "AQT0…"}
}
```

Each `sealed` value is base64 of: the byte `0x01`, an ephemeral P-256 public key (65 bytes), a 12-byte nonce, and AES-256-GCM ciphertext. The AES key is HKDF-SHA256 over the ECDH secret of the ephemeral key and the endpoint's private key, with an empty salt and info `testhooks sealed v1` followed by the ephemeral public key and the endpoint's public key. The opened `sealed` of a request is the request in the [usual shape](#get-a-request), minus the platform headers in [`HIDE_HEADERS`](../configuration/): those are dropped, not kept for `include_hidden`.

The server can't read the stored requests, so `GET /api/requests/{reqId}/types`, `GET /api/endpoints/{id}/types` and [previewing a script](#try-a-script-on-a-request) with `request_id` are `409`. Decrypt the request and send it to [`POST /api/types`](#get-a-type-for-a-body) or as the preview's `request`.

## Capture

Any method to `/h/{slug}` or `/h/{slug}/{path...}` is captured. See [Status codes](../status-codes/) for what the sender gets back.

## Health

`GET /healthz` returns `200 {"status":"ok"}`, or `503` when the database is unreachable. It never requires authentication.
