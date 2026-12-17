/**
 * Password protection for an endpoint's captured requests, done in the
 * browser with WebCrypto. Matches internal/protect on the server byte for byte:
 *
 * - PBKDF2-HMAC-SHA256(password, salt, iterations) gives 64 bytes: an AES-GCM
 *   key that wraps the private key, then the access key sent to the server.
 * - The private key is a P-256 ECDH key, wrapped as nonce(12) || AES-GCM(PKCS#8).
 * - The server seals each request with the public key: 0x01 || ephemeral
 *   public key (65) || nonce(12) || AES-GCM, keyed by HKDF-SHA256 of the ECDH
 *   secret with info "testhooks sealed v1" || ephemeral key || recipient key.
 *
 * The password and the private key never leave this tab.
 *
 * No Svelte or $lib imports, so this file also runs in Node for checks.
 */

export const PROTECT_ITERATIONS = 600_000;
/** Header carrying the access key on API calls. */
export const KEY_HEADER = 'X-Testhooks-Key';
/** WebSocket subprotocol prefix carrying the access key. */
export const WS_KEY_PREFIX = 'key.';

const SEAL_VERSION = 0x01;
const SEAL_INFO = 'testhooks sealed v1';
const PUB_SIZE = 65;
const NONCE_SIZE = 12;

const enc = new TextEncoder();
const subtle = () => globalThis.crypto.subtle;

/** What the server stores about a protected endpoint, as the API serves it. */
export interface Protection {
	version: number;
	salt: string;
	iterations: number;
	/** Only served with the right access key. */
	public_key?: string;
	/** Only served with the right access key. */
	wrapped_key?: string;
}

/** What a client sends to create a protected endpoint. */
export interface ProtectionSetup {
	version: 1;
	public_key: string;
	salt: string;
	iterations: number;
	wrapped_key: string;
	/** The access key, hex. The server keeps only its hash. */
	key: string;
}

/** Proof of the password, before the private key is unwrapped. */
export interface PasswordKeys {
	access: string;
	wrap: CryptoKey;
}

/** An endpoint whose private key is open in this tab. */
export interface Unlocked {
	access: string;
	privateKey: CryptoKey;
	publicKey: Uint8Array;
}

export class WrongPasswordError extends Error {
	constructor() {
		super('Wrong password');
		this.name = 'WrongPasswordError';
	}
}

export function toBase64(bytes: Uint8Array): string {
	let s = '';
	for (let i = 0; i < bytes.length; i++) s += String.fromCharCode(bytes[i]);
	return btoa(s);
}

export function fromBase64(b64: string): Uint8Array {
	const s = atob(b64);
	const out = new Uint8Array(s.length);
	for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i);
	return out;
}

function toHex(bytes: Uint8Array): string {
	return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

function concat(...parts: Uint8Array[]): Uint8Array {
	const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
	let at = 0;
	for (const p of parts) {
		out.set(p, at);
		at += p.length;
	}
	return out;
}

// WebCrypto wants an ArrayBuffer-backed view; copying keeps TypeScript happy
// about SharedArrayBuffer and slices alike.
function buf(bytes: Uint8Array): ArrayBuffer {
	return bytes.slice().buffer as ArrayBuffer;
}

/** Derive the wrap key and the access key from a password. */
export async function deriveKeys(password: string, salt: string, iterations: number): Promise<PasswordKeys> {
	const base = await subtle().importKey('raw', buf(enc.encode(password)), 'PBKDF2', false, ['deriveBits']);
	const bits = new Uint8Array(
		await subtle().deriveBits({ name: 'PBKDF2', hash: 'SHA-256', salt: buf(fromBase64(salt)), iterations }, base, 512)
	);
	const wrap = await subtle().importKey('raw', buf(bits.slice(0, 32)), 'AES-GCM', false, ['encrypt', 'decrypt']);
	return { wrap, access: toHex(bits.slice(32)) };
}

/** Open the wrapped private key. Throws WrongPasswordError when the password is wrong. */
export async function unwrapKey(keys: PasswordKeys, wrappedKey: string, publicKey: string): Promise<Unlocked> {
	const wrapped = fromBase64(wrappedKey);
	let pkcs8: ArrayBuffer;
	try {
		pkcs8 = await subtle().decrypt({ name: 'AES-GCM', iv: buf(wrapped.slice(0, NONCE_SIZE)) }, keys.wrap, buf(wrapped.slice(NONCE_SIZE)));
	} catch {
		throw new WrongPasswordError();
	}
	const privateKey = await subtle().importKey('pkcs8', pkcs8, { name: 'ECDH', namedCurve: 'P-256' }, false, ['deriveBits']);
	return { access: keys.access, privateKey, publicKey: fromBase64(publicKey) };
}

/** Make a key pair locked with password, to create a protected endpoint. */
export async function createProtection(password: string): Promise<{ setup: ProtectionSetup; unlocked: Unlocked }> {
	const pair = (await subtle().generateKey({ name: 'ECDH', namedCurve: 'P-256' }, true, ['deriveBits'])) as CryptoKeyPair;
	const publicKey = new Uint8Array(await subtle().exportKey('raw', pair.publicKey));
	const pkcs8 = new Uint8Array(await subtle().exportKey('pkcs8', pair.privateKey));
	const salt = toBase64(globalThis.crypto.getRandomValues(new Uint8Array(16)));
	const keys = await deriveKeys(password, salt, PROTECT_ITERATIONS);
	const iv = globalThis.crypto.getRandomValues(new Uint8Array(NONCE_SIZE));
	const ct = new Uint8Array(await subtle().encrypt({ name: 'AES-GCM', iv: buf(iv) }, keys.wrap, buf(pkcs8)));
	return {
		setup: {
			version: 1,
			public_key: toBase64(publicKey),
			salt,
			iterations: PROTECT_ITERATIONS,
			wrapped_key: toBase64(concat(iv, ct)),
			key: keys.access
		},
		unlocked: { access: keys.access, privateKey: pair.privateKey, publicKey }
	};
}

/** Decrypt a value the server sealed for this endpoint. */
export async function openSealed(key: Unlocked, sealed: string): Promise<Uint8Array> {
	const raw = fromBase64(sealed);
	if (raw.length < 1 + PUB_SIZE + NONCE_SIZE + 16 || raw[0] !== SEAL_VERSION) {
		throw new Error('Not a sealed value');
	}
	const ephPub = raw.slice(1, 1 + PUB_SIZE);
	const eph = await subtle().importKey('raw', buf(ephPub), { name: 'ECDH', namedCurve: 'P-256' }, false, []);
	const shared = await subtle().deriveBits({ name: 'ECDH', public: eph }, key.privateKey, 256);
	const hk = await subtle().importKey('raw', shared, 'HKDF', false, ['deriveBits']);
	const info = concat(enc.encode(SEAL_INFO), ephPub, key.publicKey);
	const aesBits = await subtle().deriveBits(
		{ name: 'HKDF', hash: 'SHA-256', salt: new ArrayBuffer(0), info: buf(info) },
		hk,
		256
	);
	const aes = await subtle().importKey('raw', aesBits, 'AES-GCM', false, ['decrypt']);
	const body = raw.slice(1 + PUB_SIZE);
	const plain = await subtle().decrypt(
		{ name: 'AES-GCM', iv: buf(body.slice(0, NONCE_SIZE)) },
		aes,
		buf(body.slice(NONCE_SIZE))
	);
	return new Uint8Array(plain);
}

/** Decrypt a sealed JSON value. */
export async function openSealedJSON<T>(key: Unlocked, sealed: string): Promise<T> {
	return JSON.parse(new TextDecoder().decode(await openSealed(key, sealed))) as T;
}
