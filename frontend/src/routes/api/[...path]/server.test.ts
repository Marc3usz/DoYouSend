import { afterEach, describe, expect, it, vi } from 'vitest';
import { DELETE, GET, PATCH, POST, PUT } from './+server';
import { apiOrigin } from '$lib/server/backend';

type RelayEvent = Parameters<typeof GET>[0];

type Sent = { url: string; init: RequestInit };

/** Replaces the global fetch with one that records the relayed call. */
function stubBackend(answer: () => Response) {
	const sent: Sent[] = [];
	vi.stubGlobal(
		'fetch',
		vi.fn(async (url: string, init: RequestInit) => {
			sent.push({ url, init });
			return answer();
		})
	);
	return sent;
}

function relayEvent(path: string, init: RequestInit = {}): RelayEvent {
	const url = new URL(path, 'http://localhost:3000');
	return { request: new Request(url, init), url } as unknown as RelayEvent;
}

afterEach(() => vi.unstubAllGlobals());

describe('/api relay', () => {
	it('forwards the path and query to the backend', async () => {
		const sent = stubBackend(() => new Response('{}', { status: 200 }));

		await GET(relayEvent('/api/recipients?limit=20&q=Nowak'));

		expect(sent[0]?.url).toBe(`${apiOrigin()}/api/recipients?limit=20&q=Nowak`);
		expect(sent[0]?.init.method).toBe('GET');
	});

	it('sends no body with a read', async () => {
		const sent = stubBackend(() => new Response('{}'));

		await GET(relayEvent('/api/groups'));

		expect(sent[0]?.init.body).toBeUndefined();
	});

	it.each([
		['POST', POST],
		['PUT', PUT],
		['PATCH', PATCH],
		['DELETE', DELETE]
	])('relays a %s with its method and body bytes', async (method, handler) => {
		const sent = stubBackend(() => new Response(null, { status: 204 }));
		// Real CR, LF, tab, padding and characters outside GSM-7: the relay must not touch the bytes.
		const payload = '{"body":"  Treść 😀\r\n\t  "}';

		await handler(
			relayEvent('/api/groups/1', {
				method,
				headers: { 'content-type': 'application/json' },
				body: payload
			})
		);

		expect(sent[0]?.init.method).toBe(method);
		const body = sent[0]?.init.body;
		expect(body).toBeInstanceOf(ArrayBuffer);
		expect(new Uint8Array(body as ArrayBuffer)).toEqual(new TextEncoder().encode(payload));
	});

	it('keeps a multipart import byte for byte, with its boundary', async () => {
		const sent = stubBackend(() => new Response('{}'));
		const form = new FormData();
		form.append('file', new File(['a,b\n1,2\n'], 'odbiorcy.csv', { type: 'text/csv' }));
		const request = new Request('http://localhost:3000/api/recipients/import', {
			method: 'POST',
			body: form
		});
		const contentType = request.headers.get('content-type') ?? '';

		await POST({ request, url: new URL(request.url) } as unknown as RelayEvent);

		const headers = sent[0]?.init.headers as Headers;
		expect(headers.get('content-type')).toBe(contentType);
		expect(contentType).toMatch(/^multipart\/form-data; boundary=/);
		expect(new TextDecoder().decode(sent[0]?.init.body as ArrayBuffer)).toContain('a,b\n1,2\n');
	});

	it('passes the browser cookie on and drops hop-by-hop headers', async () => {
		const sent = stubBackend(() => new Response('{}'));

		await GET(
			relayEvent('/api/auth/me', {
				headers: { cookie: 'dys_session=tok', connection: 'keep-alive', 'accept-encoding': 'gzip' }
			})
		);

		const headers = sent[0]?.init.headers as Headers;
		expect(headers.get('cookie')).toBe('dys_session=tok');
		expect(headers.has('connection')).toBe(false);
		expect(headers.has('accept-encoding')).toBe(false);
	});

	it('never follows a backend redirect on the browser behalf', async () => {
		const sent = stubBackend(() => new Response('{}'));

		await GET(relayEvent('/api/groups'));

		expect(sent[0]?.init.redirect).toBe('manual');
	});

	it('returns the backend status, text and body unchanged', async () => {
		stubBackend(
			() =>
				new Response('{"code":"not_found","message":"not found"}', {
					status: 404,
					statusText: 'Not Found',
					headers: { 'content-type': 'application/json' }
				})
		);

		const response = await GET(relayEvent('/api/groups/x'));

		expect(response.status).toBe(404);
		expect(response.statusText).toBe('Not Found');
		expect(response.headers.get('content-type')).toBe('application/json');
		expect(await response.json()).toEqual({ code: 'not_found', message: 'not found' });
	});

	it('hands every Set-Cookie of the backend to the browser separately', async () => {
		const headers = new Headers();
		headers.append(
			'set-cookie',
			'dys_session=tok; Path=/; Expires=Fri, 09 Oct 2026 22:00:00 GMT; HttpOnly'
		);
		headers.append('set-cookie', 'theme=dark; Path=/');
		stubBackend(() => new Response(null, { status: 204, headers }));

		const response = await POST(relayEvent('/api/auth/login', { method: 'POST', body: '{}' }));

		expect(response.headers.getSetCookie()).toEqual([
			'dys_session=tok; Path=/; Expires=Fri, 09 Oct 2026 22:00:00 GMT; HttpOnly',
			'theme=dark; Path=/'
		]);
	});

	it('does not copy a stale content-length or encoding onto the relayed body', async () => {
		stubBackend(
			() =>
				new Response('{}', {
					headers: { 'content-length': '999', 'content-encoding': 'gzip', 'x-request-id': 'abc' }
				})
		);

		const response = await GET(relayEvent('/api/groups'));

		expect(response.headers.has('content-encoding')).toBe(false);
		expect(response.headers.get('content-length')).not.toBe('999');
		expect(response.headers.get('x-request-id')).toBe('abc');
	});
});
