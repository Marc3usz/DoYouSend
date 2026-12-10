import { isRedirect } from '@sveltejs/kit';
import { describe, expect, it, vi } from 'vitest';
import { actions, load } from './+page.server';

type LoadEvent = Parameters<typeof load>[0];
type ActionEvent = Parameters<NonNullable<(typeof actions)[string]>>[0];

const admin = { id: 'u1', email: 'admin@example.test', fullName: 'Piotr', role: 'admin' };

function loadEvent(search: string, user: unknown = null): LoadEvent {
	return {
		locals: { user },
		url: new URL(`http://localhost/login${search}`)
	} as unknown as LoadEvent;
}

/** What load() threw: a redirect, or undefined when it returned. */
function loadResult(event: LoadEvent) {
	try {
		return { data: load(event), redirect: undefined };
	} catch (thrown) {
		if (!isRedirect(thrown)) throw thrown;
		return { data: undefined, redirect: thrown };
	}
}

describe('login load', () => {
	it('shows the form to a visitor', () => {
		expect(loadResult(loadEvent('')).data).toEqual({ backendDown: false });
	});

	it('tells the form when the session could not be checked', () => {
		expect(loadResult(loadEvent('?powod=serwer')).data).toEqual({ backendDown: true });
	});

	it('sends an already signed-in user on to the page they wanted', () => {
		const { redirect } = loadResult(loadEvent('?next=%2Fhistoria', admin));

		expect(redirect).toMatchObject({ status: 303, location: '/historia' });
	});

	it.each(['//evil.example.test', 'https://evil.example.test', '/\\evil.example.test', '/login'])(
		'never redirects a signed-in user to %s',
		(next) => {
			const { redirect } = loadResult(loadEvent(`?next=${encodeURIComponent(next)}`, admin));

			expect(redirect).toMatchObject({ status: 303, location: '/' });
		}
	);
});

/** What the action threw (SvelteKit redirects are thrown), or undefined when it returned. */
async function thrownBy(run: () => unknown): Promise<unknown> {
	try {
		await run();
	} catch (thrown) {
		return thrown;
	}
	return undefined;
}

const action = () => {
	const fn = actions.default;
	if (!fn) throw new Error('no default action');
	return fn;
};

/** A backend that logs in with `answer`, setting `cookie` as the session. */
const backend = (status: number, body: unknown, cookie?: string): typeof fetch =>
	vi.fn(
		async () =>
			new Response(JSON.stringify(body), {
				status,
				headers: cookie ? { 'set-cookie': cookie } : {}
			})
	);

function actionEvent(fields: Record<string, string>, fetch: typeof globalThis.fetch, next = '') {
	const form = new FormData();
	for (const [k, v] of Object.entries(fields)) form.append(k, v);
	const cookies = { set: vi.fn() };
	const event = {
		request: new Request('http://localhost/login', { method: 'POST', body: form }),
		url: new URL(`http://localhost/login${next}`),
		fetch,
		cookies
	} as unknown as ActionEvent;
	return { event, cookies };
}

const noCall: typeof fetch = async () => {
	throw new Error('the API must not be called');
};

describe('login action', () => {
	it.each([
		['no e-mail', { email: '', password: 'x' }],
		['a blank e-mail', { email: '   ', password: 'x' }],
		['no password', { email: 'admin@example.test', password: '' }],
		['neither', {}]
	])('asks for both fields when there is %s, without calling the API', async (_name, fields) => {
		const { event, cookies } = actionEvent(fields, noCall);

		const result = await action()(event);

		expect(result).toMatchObject({ status: 400, data: { failure: 'Wpisz e-mail i hasło.' } });
		expect(cookies.set).not.toHaveBeenCalled();
	});

	it('keeps the typed e-mail, but never the password, when the login fails', async () => {
		const { event } = actionEvent(
			{ email: 'admin@example.test', password: 'zle-haslo' },
			backend(401, { code: 'invalid_credentials', message: 'x' })
		);

		const result = await action()(event);

		expect(result).toMatchObject({ status: 401, data: { email: 'admin@example.test' } });
		expect(JSON.stringify(result)).not.toContain('zle-haslo');
	});

	it.each([
		['invalid_credentials', 401],
		['too_many_attempts', 429]
	])('maps the backend code %s to status %i', async (code, status) => {
		const { event } = actionEvent(
			{ email: 'admin@example.test', password: 'x' },
			backend(status, { code, message: 'x' })
		);

		await expect(action()(event)).resolves.toMatchObject({ status });
	});

	it('blames the server, not the user, when the backend is down', async () => {
		const { event } = actionEvent({ email: 'admin@example.test', password: 'x' }, backend(500, {}));

		await expect(action()(event)).resolves.toMatchObject({ status: 503 });
	});

	it('blames the server when the backend cannot be reached at all', async () => {
		const unreachable: typeof globalThis.fetch = async () => {
			throw new TypeError('fetch failed');
		};
		const { event, cookies } = actionEvent(
			{ email: 'admin@example.test', password: 'x' },
			unreachable
		);

		await expect(action()(event)).resolves.toMatchObject({ status: 503 });
		expect(cookies.set).not.toHaveBeenCalled();
	});

	it('sets a hardened session cookie and redirects on success', async () => {
		const { event, cookies } = actionEvent(
			{ email: 'admin@example.test', password: 'haslo-admina-123' },
			backend(200, admin, 'dys_session=tok123; Path=/; Max-Age=3600; HttpOnly')
		);

		const thrown = await thrownBy(() => action()(event));

		expect(isRedirect(thrown) && thrown.status === 303 && thrown.location).toBe('/');
		expect(cookies.set).toHaveBeenCalledOnce();
		const [name, value, options] = cookies.set.mock.calls[0] ?? [];
		expect(name).toBe('dys_session');
		expect(value).toBe('tok123');
		expect(options).toMatchObject({ path: '/', httpOnly: true, sameSite: 'lax' });
		expect(options.expires).toBeInstanceOf(Date);
	});

	it('returns to the page the user came from', async () => {
		const { event } = actionEvent(
			{ email: 'admin@example.test', password: 'x' },
			backend(200, admin, 'dys_session=t; Path=/; Max-Age=60'),
			`?next=${encodeURIComponent('/historia?strona=2')}`
		);

		const thrown = await thrownBy(() => action()(event));

		expect(isRedirect(thrown) && thrown.location).toBe('/historia?strona=2');
	});

	it('does not follow a next parameter that points to another site', async () => {
		const { event } = actionEvent(
			{ email: 'admin@example.test', password: 'x' },
			backend(200, admin, 'dys_session=t; Path=/; Max-Age=60'),
			`?next=${encodeURIComponent('//evil.example.test/phish')}`
		);

		const thrown = await thrownBy(() => action()(event));

		expect(isRedirect(thrown) && thrown.location).toBe('/');
	});
});
