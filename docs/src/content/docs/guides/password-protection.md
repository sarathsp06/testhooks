---
title: Password-protected endpoints
description: Encrypt what an endpoint captures, so only someone with its password can read it.
---

Normally anyone with an endpoint's page link can read what it captured. Turn on **Protect with a password** when you create an endpoint and its requests are encrypted before they're stored or shown. Opening the page then asks for the password.

Use it for traffic that shouldn't be readable by whoever happens to get the link: real customer payloads, tokens in headers, anything you'd rather not leave lying around on a shared server.

## Turn it on

On the home page, tick **Protect with a password** and enter a password twice before **Create endpoint**. Protection is set when the endpoint is created. It can't be added to an existing endpoint, removed, or have its password changed later; create a new endpoint instead.

The URL still accepts webhooks from anyone, as every endpoint does. The password protects what they send, not who can send. To reject forged deliveries, add [signature verification](../signatures/) as well.

## What it protects

| | Without the password | With it |
|---|---|---|
| Requests: method, path, query, headers, body, client IP, signature result | Encrypted | Readable in the browser |
| Forward results and the reply sent to the sender | Encrypted | Readable in the browser |
| Settings: forward URL, scripts, signature options | Not shown, and can't be changed | Shown and editable |
| Deleting the endpoint or its requests | Refused | Allowed |
| The live view | Refused | Allowed |
| The endpoint's name, URL, mode, creation time, and each request's size and arrival time | Visible | Visible |

Needing the password to change settings matters as much as the encryption. Otherwise anyone with the link could point the forward URL at their own server and receive every future request in plain text.

## How it works

1. When you create the endpoint, your browser makes a key pair. The server gets the public key. The private key is locked with a key derived from your password (PBKDF2-SHA256, 600,000 rounds) and stored next to it.
2. When a webhook arrives, the server handles it as usual (signature check, transform, forward, reply), then encrypts the request with the public key before storing or streaming it. The server can lock data with the public key but can't unlock it.
3. When you open the page and enter the password, your browser derives the key again, fetches the locked private key, unlocks it and decrypts the requests. The password and the private key never leave the browser.

The same password also derives an *access key* that the browser sends with every API call and with the live connection. The server keeps only a hash of it and refuses requests without it.

## What it doesn't do

- **It doesn't hide traffic from whoever runs the server.** The server must read each request to forward it, run your scripts and verify signatures, so it sees it in plain text while handling it. What it stores and shows is encrypted. If you don't trust the server's operator, [self-host it](../../getting-started/installation/).
- **A lost password can't be recovered.** Nobody, including the server, can decrypt the requests without it.
- **A weak password can be guessed** by someone who has a copy of the database: the locked private key is stored there. Use a long password.
- **Some features need the browser.** The server can't read the stored requests, so "types from traffic" over an endpoint's history (`GET /api/endpoints/{id}/types`) and trying a script on a stored request by its ID return `409`. In the UI both still work: the browser decrypts the request and sends it along.
- **The command line and `testhooks mcp` can't unlock endpoints yet.** They get the same `403` as anyone without the password.
- **The key is kept for the tab, not saved.** Reloading the page asks for the password again. In browser mode, protected requests are not saved in the browser's local storage either.

## From the API

The [REST API](../../reference/api/#password-protected-endpoints) describes the fields, the `X-Testhooks-Key` header and the sealed format, so any client can do what the browser does.
