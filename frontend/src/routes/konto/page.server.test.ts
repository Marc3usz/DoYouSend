import { describe, expect, it, vi } from 'vitest';
import { actions, load } from './+page.server';

type ActionEvent = Parameters<NonNullable<(typeof actions)[string]>>[0];
type LoadEvent = Parameters<typeof load>[0];

const password = () => {
	const fn = actions.password;
	if (!fn) throw new Error('no password action');
	return fn;
};

const noCall: typeof fetch = async () => {
	throw new Error('the API must not be called');
};

/** Answers PUT /api/auth/password with `status`, optionally issuing a session cookie. */
function backend(status: number, body?: unknown, cookie?: string) {
	const sent: unknown[] = [];
	const fetch: typeof globalThis.fetch = async (_input, init) => {
		sent.push(typeof init?.body === 'string' ? JSON.parse(init.body) : undefined);
		return new Response(body === undefined ? null : JSON.stringify(body), {
			status,
			headers: cookie ? { 'set-cookie': cookie } : {}
		});
	};
	return { fetch, sent };
}

function event(fields: Record<string, string>, fetch: typeof globalThis.fetch) {
	const form = new FormData();
	for (const [k, v] of Object.entries(fields)) form.append(k, v);
	const cookies = { set: vi.fn() };
	return {
		event: {
			request: new Request('http://localhost/konto', { method: 'POST', body: form }),
			fetch,
			cookies
		} as unknown as ActionEvent,
		cookies
	};
}

const valid = {
	currentPassword: 'stare-haslo-1234',
	newPassword: 'nowe-haslo-56789',
	repeat: 'nowe-haslo-56789'
};

describe('konto load', () => {
	it('returns the addresses the user may send from', async () => {
		const options = { defaultId: 'own', items: [] };
		const fetch: typeof globalThis.fetch = async () =>
			new Response(JSON.stringify(options), { status: 200 });

		await expect(load({ fetch } as unknown as LoadEvent)).resolves.toEqual({ senders: options });
	});

	it('still renders the page when the sender list cannot be loaded', async () => {
		const fetch: typeof globalThis.fetch = async () => new Response(null, { status: 500 });

		await expect(load({ fetch } as unknown as LoadEvent)).resolves.toEqual({ senders: null });
	});
});

describe('konto password action', () => {
	it.each([
		['no current password', { ...valid, currentPassword: '' }, 'currentPassword'],
		[
			'a short new password',
			{ ...valid, newPassword: 'krotkie', repeat: 'krotkie' },
			'newPassword'
		],
		[
			'an unchanged password',
			{ ...valid, newPassword: valid.currentPassword, repeat: valid.currentPassword },
			'newPassword'
		],
		['a mismatched repeat', { ...valid, repeat: 'inne-haslo-123456' }, 'repeat']
	])('refuses %s without calling the API', async (_name, fields, field) => {
		const { event: e, cookies } = event(fields, noCall);

		const result = await password()(e);

		expect(result).toMatchObject({ status: 400, data: { failure: null } });
		expect(Object.keys((result as { data: { fields: object } }).data.fields)).toContain(field);
		expect(cookies.set).not.toHaveBeenCalled();
	});

	it('sends both passwords and keeps the browser signed in with the new session', async () => {
		const api = backend(204, undefined, 'dys_session=nowy-token; Path=/; Max-Age=3600; HttpOnly');
		const { event: e, cookies } = event(valid, api.fetch);

		const result = await password()(e);

		expect(api.sent).toEqual([
			{ currentPassword: valid.currentPassword, newPassword: valid.newPassword }
		]);
		expect(result).toMatchObject({ done: expect.stringContaining('Hasło zostało zmienione') });
		expect(cookies.set).toHaveBeenCalledOnce();
		const [name, value, options] = cookies.set.mock.calls[0] ?? [];
		expect(name).toBe('dys_session');
		expect(value).toBe('nowy-token');
		expect(options).toMatchObject({ path: '/', httpOnly: true, sameSite: 'lax' });
		expect(options.expires).toBeInstanceOf(Date);
	});

	it('does not send the repeat field to the backend', async () => {
		const api = backend(204, undefined, 'dys_session=t; Path=/; Max-Age=60');

		await password()(event(valid, api.fetch).event);

		expect(JSON.stringify(api.sent)).not.toContain('repeat');
	});

	it('names the current password when it is wrong, and keeps the old cookie', async () => {
		const api = backend(403, { code: 'wrong_password', message: 'x' });
		const { event: e, cookies } = event(valid, api.fetch);

		const result = await password()(e);

		expect(result).toMatchObject({
			status: 403,
			data: { fields: { currentPassword: 'Obecne hasło jest nieprawidłowe.' } }
		});
		expect(cookies.set).not.toHaveBeenCalled();
	});

	it.each([
		['too_many_attempts', 429, /Za dużo nieudanych prób/],
		['unauthenticated', 401, /Sesja wygasła/]
	])('explains %s with a general message', async (code, status, text) => {
		const api = backend(status, { code, message: 'x' });

		const result = await password()(event(valid, api.fetch).event);

		expect(result).toMatchObject({ status });
		expect((result as { data: { failure: string } }).data.failure).toMatch(text);
	});

	it('never echoes a password back to the page', async () => {
		const api = backend(403, { code: 'wrong_password', message: 'x' });

		const result = await password()(event(valid, api.fetch).event);

		expect(JSON.stringify(result)).not.toContain(valid.currentPassword);
		expect(JSON.stringify(result)).not.toContain(valid.newPassword);
	});
});
