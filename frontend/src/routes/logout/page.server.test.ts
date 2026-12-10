import { isRedirect } from '@sveltejs/kit';
import { describe, expect, it, vi } from 'vitest';
import { actions, load } from './+page.server';

type ActionEvent = Parameters<NonNullable<(typeof actions)[string]>>[0];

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

function actionEvent(fetch: typeof globalThis.fetch) {
	const cookies = { delete: vi.fn() };
	return { event: { fetch, cookies } as unknown as ActionEvent, cookies };
}

describe('logout', () => {
	it('does not log out on a plain GET, so a prefetched link cannot end a session', () => {
		let thrown: unknown;
		try {
			load({} as Parameters<typeof load>[0]);
		} catch (e) {
			thrown = e;
		}

		expect(isRedirect(thrown) && thrown.location).toBe('/');
	});

	it('ends the session at the backend, drops the cookie and goes to the login page', async () => {
		const fetch = vi.fn(async () => new Response(null, { status: 204 }));
		const { event, cookies } = actionEvent(fetch as unknown as typeof globalThis.fetch);

		const thrown = await thrownBy(() => action()(event));

		expect(fetch).toHaveBeenCalledOnce();
		expect(fetch.mock.calls[0]).toMatchObject(['/api/auth/logout', { method: 'POST' }]);
		expect(cookies.delete).toHaveBeenCalledWith('dys_session', { path: '/' });
		expect(isRedirect(thrown) && thrown.status === 303 && thrown.location).toBe('/login');
	});

	it.each([
		['the session already ended', async () => new Response(null, { status: 401 })],
		[
			'the backend is down',
			async () => {
				throw new TypeError('fetch failed');
			}
		]
	])('still drops the cookie when %s', async (_name, backend) => {
		const { event, cookies } = actionEvent(backend as typeof globalThis.fetch);

		const thrown = await thrownBy(() => action()(event));

		expect(cookies.delete).toHaveBeenCalledWith('dys_session', { path: '/' });
		expect(isRedirect(thrown) && thrown.location).toBe('/login');
	});
});
