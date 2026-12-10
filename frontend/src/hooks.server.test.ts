import { isHttpError, isRedirect, type Handle, type HandleFetch } from '@sveltejs/kit';
import { describe, expect, it, vi } from 'vitest';
import { handle, handleFetch } from './hooks.server';
import { apiOrigin } from '$lib/server/backend';

type HandleInput = Parameters<Handle>[0];
type FetchInput = Parameters<HandleFetch>[0];

const ORIGIN = 'http://localhost:3000';

const sender = { id: 'u2', email: 'dyrektor@example.test', fullName: 'Anna', role: 'sender' };
const admin = { id: 'u1', email: 'admin@example.test', fullName: 'Piotr', role: 'admin' };

/** A backend answer for GET /api/auth/me. */
const meAnswers = (status: number, body?: unknown): typeof fetch =>
	vi.fn(async () => new Response(body === undefined ? null : JSON.stringify(body), { status }));

function pageEvent(path: string, opts: { token?: string; fetch?: typeof fetch } = {}) {
	const locals: { user?: unknown } = {};
	const event = {
		url: new URL(path, ORIGIN),
		cookies: { get: (name: string) => (name === 'dys_session' ? opts.token : undefined) },
		fetch: opts.fetch ?? meAnswers(401),
		locals
	} as unknown as HandleInput['event'];
	return { event, locals };
}

/** Runs the handle hook and returns what resolve() produced or what the hook threw. */
async function run(path: string, opts: { token?: string; fetch?: typeof fetch } = {}) {
	const { event, locals } = pageEvent(path, opts);
	const resolve = vi.fn(async () => new Response('page'));
	try {
		const response = await handle({ event, resolve } as unknown as HandleInput);
		return { response, thrown: undefined, resolve, locals };
	} catch (thrown) {
		return { response: undefined, thrown, resolve, locals };
	}
}

function redirectTarget(thrown: unknown): string {
	if (!isRedirect(thrown)) throw new Error(`expected a redirect, got ${String(thrown)}`);
	expect(thrown.status).toBe(303);
	return thrown.location;
}

describe('handle: visitors without a session', () => {
	it('lets them open the login page without asking the backend', async () => {
		const fetch = meAnswers(200, admin);

		const { response, resolve, locals } = await run('/login', { fetch });

		expect(response?.status).toBe(200);
		expect(resolve).toHaveBeenCalledOnce();
		expect(locals.user).toBeNull();
		expect(fetch).not.toHaveBeenCalled();
	});

	it.each([
		['/wiadomosci', '/login?next=%2Fwiadomosci'],
		['/historia?strona=2', '/login?next=%2Fhistoria%3Fstrona%3D2'],
		['/admin/uzytkownicy', '/login?next=%2Fadmin%2Fuzytkownicy']
	])('sends %s to the login page and brings them back', async (path, location) => {
		const { thrown, resolve } = await run(path);

		expect(redirectTarget(thrown)).toBe(location);
		expect(resolve).not.toHaveBeenCalled();
	});

	it('sends the start page to a plain login page', async () => {
		const { thrown } = await run('/');

		expect(redirectTarget(thrown)).toBe('/login');
	});
});

describe('handle: signed-in users', () => {
	it('puts the user in locals and renders the page', async () => {
		const { response, locals } = await run('/wiadomosci', {
			token: 'tok',
			fetch: meAnswers(200, sender)
		});

		expect(response?.status).toBe(200);
		expect(locals.user).toEqual(sender);
	});

	it('asks the backend who the cookie belongs to', async () => {
		const fetch = meAnswers(200, sender);

		await run('/wiadomosci', { token: 'tok', fetch });

		expect(fetch).toHaveBeenCalledOnce();
		expect(vi.mocked(fetch).mock.calls[0]?.[0]).toBe('/api/auth/me');
	});

	it.each(['/odbiorcy', '/odbiorcy/123', '/grupy', '/admin', '/admin/ustawienia'])(
		'keeps a sender out of %s with a 403',
		async (path) => {
			const { thrown, resolve } = await run(path, { token: 'tok', fetch: meAnswers(200, sender) });

			expect(isHttpError(thrown, 403)).toBe(true);
			expect(resolve).not.toHaveBeenCalled();
		}
	);

	it.each(['/odbiorcy', '/grupy', '/admin/nadawcy'])(
		'lets an administrator into %s',
		async (path) => {
			const { response } = await run(path, { token: 'tok', fetch: meAnswers(200, admin) });

			expect(response?.status).toBe(200);
		}
	);
});

describe('handle: a cookie the backend does not accept', () => {
	it('treats an expired session as logged out, without blaming the server', async () => {
		const { thrown, locals } = await run('/wiadomosci', { token: 'old', fetch: meAnswers(401) });

		expect(redirectTarget(thrown)).toBe('/login?next=%2Fwiadomosci');
		expect(locals.user).toBeNull();
	});

	it('says the server is down when the backend answers 5xx', async () => {
		const { thrown } = await run('/wiadomosci', { token: 'tok', fetch: meAnswers(503) });

		expect(redirectTarget(thrown)).toBe('/login?next=%2Fwiadomosci&powod=serwer');
	});

	it('says the server is down when the backend cannot be reached', async () => {
		const fetch: typeof globalThis.fetch = vi.fn(async () => {
			throw new TypeError('fetch failed');
		});

		const { thrown } = await run('/', { token: 'tok', fetch });

		expect(redirectTarget(thrown)).toBe('/login?powod=serwer');
	});

	it('still renders the login page, so the user can sign in again', async () => {
		const { response } = await run('/login', { token: 'old', fetch: meAnswers(401) });

		expect(response?.status).toBe(200);
	});
});

describe('handle: the /api passthrough', () => {
	it('is never redirected, whatever the session: the backend decides', async () => {
		const { response, resolve } = await run('/api/groups');

		expect(response?.status).toBe(200);
		expect(resolve).toHaveBeenCalledOnce();
	});
});

describe('handleFetch', () => {
	const sessionEvent = (token?: string) =>
		({
			url: new URL('/wiadomosci', ORIGIN),
			cookies: { get: (name: string) => (name === 'dys_session' ? token : undefined) }
		}) as unknown as FetchInput['event'];

	async function run(url: string, init: RequestInit, token?: string) {
		const forwarded: Request[] = [];
		const fetch = vi.fn(async (input: Request | string | URL) => {
			forwarded.push(input instanceof Request ? input : new Request(input));
			return new Response('ok');
		}) as unknown as typeof globalThis.fetch;

		await handleFetch({
			event: sessionEvent(token),
			request: new Request(url, init),
			fetch
		} as unknown as FetchInput);

		return forwarded;
	}

	it('sends same-origin /api calls to the backend with the session cookie', async () => {
		const [sent] = await run(`${ORIGIN}/api/batches?limit=5`, {}, 'tok');

		expect(sent?.url).toBe(`${apiOrigin()}/api/batches?limit=5`);
		expect(sent?.headers.get('cookie')).toBe('dys_session=tok');
	});

	it('sends no cookie when there is no session', async () => {
		const [sent] = await run(`${ORIGIN}/api/auth/login`, {});

		expect(sent?.headers.has('cookie')).toBe(false);
	});

	it('does not let a request header impersonate another session', async () => {
		const [sent] = await run(
			`${ORIGIN}/api/groups`,
			{ headers: { cookie: 'dys_session=stolen' } },
			'mine'
		);

		expect(sent?.headers.get('cookie')).toBe('dys_session=mine');
	});

	it('forwards the method and body of a write', async () => {
		const [sent] = await run(
			`${ORIGIN}/api/groups`,
			{ method: 'POST', headers: { 'content-type': 'application/json' }, body: '{"name":"Rada"}' },
			'tok'
		);

		expect(sent?.method).toBe('POST');
		expect(await sent?.text()).toBe('{"name":"Rada"}');
		expect(sent?.headers.get('content-type')).toBe('application/json');
	});

	it('sends a read without a body', async () => {
		const [sent] = await run(`${ORIGIN}/api/groups`, {}, 'tok');

		expect(sent?.method).toBe('GET');
		expect(sent?.body).toBeNull();
	});

	it.each([
		['another origin', 'https://other.example.test/api/groups'],
		['a path outside /api', `${ORIGIN}/wiadomosci`]
	])('leaves %s alone, without the session cookie', async (_name, url) => {
		const [sent] = await run(url, {}, 'tok');

		expect(sent?.url).toBe(url);
		expect(sent?.headers.has('cookie')).toBe(false);
	});
});
