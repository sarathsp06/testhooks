/**
 * Typed fetch wrapper for the /api/* REST endpoints.
 * Matches handler/api.go routes exactly.
 */
import type { Endpoint, CapturedRequest, PaginatedRequests, Limits } from './types';
import { auth } from './auth.svelte';
import { KEY_HEADER } from './protect';
import { activeAccessKey, openRequest } from './unlocked';

const BASE = '/api';

/**
 * Auth token for API requests, sent as a Bearer token. When AUTH_TOKEN is not
 * set on the server, all requests pass through without auth. Token state lives
 * in auth.svelte.ts; these wrappers are kept for existing callers.
 */
export function getAuthToken(): string {
	return auth.token;
}

export function setAuthToken(token: string) {
	if (token) auth.save(token);
	else auth.signOut();
}

/**
 * Client identity for UX convenience (not access control).
 * Generated once per browser and stored in localStorage. Sent as X-Client-ID
 * header so the server can associate endpoints with this browser and filter
 * the endpoint list accordingly.
 */
const CLIENT_ID_KEY = 'testhooks_client_id';

export function getClientId(): string {
	let id = localStorage.getItem(CLIENT_ID_KEY);
	if (!id) {
		id = crypto.randomUUID();
		localStorage.setItem(CLIENT_ID_KEY, id);
	}
	return id;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
	for (;;) {
		const headers: Record<string, string> = {
			'Content-Type': 'application/json',
			...((init?.headers as Record<string, string>) ?? {})
		};

		// Add auth token if available.
		const token = auth.token;
		if (token) {
			headers['Authorization'] = `Bearer ${token}`;
		}

		// Add client identity for endpoint filtering.
		headers['X-Client-ID'] = getClientId();

		// A password-protected endpoint's access key, once unlocked.
		const access = activeAccessKey();
		if (access) headers[KEY_HEADER] = access;

		const res = await fetch(`${BASE}${path}`, {
			...init,
			headers
		});
		if (res.status === 401) {
			// Ask for a token, then retry the same request with it.
			await auth.requireToken(token);
			continue;
		}
		if (!res.ok) {
			const body = await res.json().catch(() => ({ error: res.statusText }));
			throw new Error(body.error || `HTTP ${res.status}`);
		}
		if (res.status === 204) return undefined as T;
		return res.json();
	}
}

/**
 * Check a candidate token against the server without storing it.
 * Returns true if the server accepts it (or doesn't require auth).
 */
export async function verifyAuthToken(token: string): Promise<boolean> {
	const res = await fetch(`${BASE}/endpoints?limit=1`, {
		headers: { Authorization: `Bearer ${token}`, 'X-Client-ID': getClientId() }
	});
	if (res.status === 401) return false;
	if (!res.ok) throw new Error(`Server error (HTTP ${res.status})`);
	return true;
}

/**
 * Make a cheap authenticated call so a missing or stale token surfaces the
 * sign-in prompt. Used when a WebSocket can't connect, since browsers don't
 * expose the upgrade's 401 status.
 */
export async function checkAuth(): Promise<void> {
	try {
		await request<unknown>('/endpoints?limit=1');
	} catch {
		// Network or server errors are handled by the caller's reconnect logic.
	}
}

// --- Endpoints ---

export function createEndpoint(
	opts: {
		name?: string;
		/** Start of the URL, e.g. "stripe" for /h/stripe-acid-fable-gully. */
		slug_name?: string;
		mode?: 'server' | 'browser';
		config?: Record<string, unknown>;
	} = {}
) {
	return request<Endpoint>('/endpoints', {
		method: 'POST',
		body: JSON.stringify({
			name: opts.name ?? '',
			slug_name: opts.slug_name ?? '',
			mode: opts.mode ?? 'server',
			config: opts.config
		})
	});
}

export async function listEndpoints(): Promise<Endpoint[]> {
	const resp = await request<{
		endpoints: Endpoint[];
		limit: number;
		offset: number;
	}>('/endpoints');
	return resp.endpoints;
}

export function getEndpoint(id: string) {
	return request<Endpoint>(`/endpoints/${id}`);
}

export function getEndpointBySlug(slug: string) {
	return request<Endpoint>(`/slug/${slug}`);
}

export function updateEndpoint(
	id: string,
	patch: {
		name?: string;
		/** Give the endpoint a new URL: this name (or none) and three new words. */
		slug_name?: string;
		mode?: 'server' | 'browser';
		config?: Record<string, unknown>;
	}
) {
	return request<Endpoint>(`/endpoints/${id}`, {
		method: 'PATCH',
		body: JSON.stringify(patch)
	});
}

export function deleteEndpoint(id: string) {
	return request<void>(`/endpoints/${id}`, { method: 'DELETE' });
}

/**
 * Get fresh webhook-id, webhook-timestamp and webhook-signature headers for a
 * body this tab is about to forward (signature.resign). The secret stays on
 * the server, which first checks that `captured` is signed with it.
 */
export function resignRequest(endpointId: string, captured: CapturedRequest, body: string) {
	return request<{ headers: Record<string, string> }>(`/endpoints/${endpointId}/resign`, {
		method: 'POST',
		body: JSON.stringify({
			request: { id: captured.id, headers: captured.headers, body: captured.body ?? '', body_encoding: captured.body_encoding },
			body
		})
	});
}

// --- Types ---

/** The languages a body's type can be written in, in menu order. */
export const TYPE_LANGS = [
	{ id: 'typescript', label: 'TypeScript' },
	{ id: 'zod', label: 'Zod' },
	{ id: 'jsonschema', label: 'JSON Schema' },
	{ id: 'go', label: 'Go' },
	{ id: 'pydantic', label: 'Pydantic' }
] as const;
export type TypeLang = (typeof TYPE_LANGS)[number]['id'];

/**
 * A type for a JSON body, guessed on the server so the UI, the API, the CLI
 * and the MCP server all give the same answer. The body goes inline because
 * a browser-mode request is never stored. The name defaults to the body's
 * event, as InvoicePaidPayload.
 */
export function generateTypes(lang: TypeLang, body: string, name?: string) {
	return request<{ lang: string; name: string; from: number; code: string }>('/types', {
		method: 'POST',
		body: JSON.stringify({ lang, body, ...(name ? { name } : {}) })
	});
}

// --- Limits ---

export function getLimits() {
	return request<Limits>('/limits');
}

/** The "I'd pay for that" click. Counted once per browser; returns how many people have asked. */
export function recordUpgradeInterest(endpointId: string) {
	return request<{ count: number }>('/upgrade-interest', {
		method: 'POST',
		body: JSON.stringify({ endpoint_id: endpointId })
	});
}

// --- Requests ---

/** Requests of a password-protected endpoint arrive sealed and are opened here. */
export async function listRequests(endpointId: string, limit = 50, offset = 0) {
	const res = await request<PaginatedRequests>(
		`/endpoints/${endpointId}/requests?limit=${limit}&offset=${offset}`
	);
	return { ...res, requests: await Promise.all(res.requests.map(openRequest)) };
}

export async function getRequest(reqId: string) {
	return openRequest(await request<CapturedRequest>(`/requests/${reqId}`));
}

export function deleteRequest(reqId: string) {
	return request<void>(`/requests/${reqId}`, { method: 'DELETE' });
}

export function deleteAllRequests(endpointId: string) {
	return request<void>(`/endpoints/${endpointId}/requests`, {
		method: 'DELETE'
	});
}
