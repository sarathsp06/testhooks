/**
 * The password-protected endpoint this tab has unlocked, and decryption of
 * what the server sends for it. The key lives in memory only: reloading the
 * page asks for the password again.
 */
import type { CapturedRequest, Endpoint, WSMessage } from './types';
import { openSealedJSON, type Protection, type Unlocked } from './protect';

interface Active {
	/** The endpoint's public key, base64, to tell which endpoint this is. */
	publicKey: string;
	/** Sent before the private key is open, to fetch the wrapped key. */
	access: string;
	key: Unlocked | null;
}

let active: Active | null = null;

/** The protection settings of an endpoint, or undefined when it has none. */
export function protectionOf(ep: Endpoint | null | undefined): Protection | undefined {
	return (ep?.config?.protection as Protection | undefined) ?? undefined;
}

/** The access key to send with API calls and the WebSocket, if any. */
export function activeAccessKey(): string | undefined {
	return active?.access;
}

/** Whether this tab holds the open key for ep. */
export function isUnlocked(ep: Endpoint): boolean {
	const p = protectionOf(ep);
	return !p || (!!active?.key && !!p.public_key && active.publicKey === p.public_key);
}

/** Send access with API calls, before the private key is open. */
export function tryAccessKey(access: string) {
	active = { publicKey: '', access, key: null };
}

/** Keep key open for the endpoint with this public key. */
export function setUnlocked(publicKey: string, key: Unlocked) {
	active = { publicKey, access: key.access, key };
}

export function lock() {
	active = null;
}

function openKey(): Unlocked {
	if (!active?.key) throw new Error('This endpoint is password-protected. Unlock it to see its requests.');
	return active.key;
}

async function openPart<T>(value: T): Promise<T> {
	const sealed = (value as { sealed?: string } | undefined)?.sealed;
	return sealed ? openSealedJSON<T>(openKey(), sealed) : value;
}

/**
 * A request as the server sends it for a protected endpoint is a sealed
 * envelope; open it into the ordinary shape. Other requests pass through.
 */
export async function openRequest(req: CapturedRequest): Promise<CapturedRequest> {
	if (!req.sealed) return req;
	const inner = await openSealedJSON<CapturedRequest>(openKey(), req.sealed);
	const out: CapturedRequest = {
		...inner,
		id: req.id,
		endpoint_id: req.endpoint_id,
		created_at: req.created_at,
		size: req.size,
		forward_result: req.forward_result ? await openPart(req.forward_result) : undefined,
		response_info: req.response_info ? await openPart(req.response_info) : undefined
	};
	delete out.sealed;
	return out;
}

/** Open the sealed parts of a WebSocket message. */
export async function openMessage(msg: WSMessage): Promise<WSMessage> {
	switch (msg.type) {
		case 'request':
			return { ...msg, data: await openRequest(msg.data as CapturedRequest) };
		case 'response_needed': {
			const data = msg.data as { request_id: string; request: CapturedRequest };
			return { ...msg, data: { ...data, request: await openRequest(data.request) } };
		}
		case 'response_info':
		case 'forward_result':
			return { ...msg, data: await openPart(msg.data) };
		default:
			return msg;
	}
}
