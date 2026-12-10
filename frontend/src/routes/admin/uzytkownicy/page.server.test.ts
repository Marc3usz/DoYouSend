import { describe, expect, it } from 'vitest';
import { actions, load } from './+page.server';

type ActionEvent = Parameters<NonNullable<(typeof actions)[string]>>[0];
type LoadEvent = Parameters<typeof load>[0];

const ID = '00000000-0000-4000-8000-000000000001';

type Call = { method: string; url: string; body: unknown };

/** A fake backend: each route answers (status, body); everything else is a 500. */
function backend(routes: Record<string, [number, unknown?]>) {
	const calls: Call[] = [];
	const fetch: typeof globalThis.fetch = async (input, init) => {
		const method = init?.method ?? 'GET';
		const url = String(input);
		calls.push({
			method,
			url,
			body: typeof init?.body === 'string' ? JSON.parse(init.body) : undefined
		});
		const [status, body] = routes[`${method} ${url}`] ?? [500];
		return new Response(body === undefined ? null : JSON.stringify(body), { status });
	};
	return { fetch, calls };
}

function action(name: string) {
	const fn = actions[name];
	if (!fn) throw new Error(`no action ${name}`);
	return fn;
}

function event(fields: [string, string][], fetch: typeof globalThis.fetch): ActionEvent {
	const form = new FormData();
	for (const [k, v] of fields) form.append(k, v);
	const request = new Request('http://localhost/admin/uzytkownicy', { method: 'POST', body: form });
	return { request, fetch } as unknown as ActionEvent;
}

const user = {
	id: ID,
	email: 'anna@example.test',
	fullName: 'Anna Testowa',
	role: 'sender',
	disabled: false
};

describe('uzytkownicy load', () => {
	const run = (fetch: typeof globalThis.fetch) => load({ fetch } as unknown as LoadEvent);

	it('returns the users and their sender identities', async () => {
		const { fetch } = backend({
			'GET /api/users': [200, [user]],
			'GET /api/admin/senders': [200, { items: [] }]
		});

		await expect(run(fetch)).resolves.toEqual({
			users: [user],
			senders: { items: [] },
			loadFailed: false
		});
	});

	it('still shows the user table when only the sender list fails', async () => {
		const { fetch } = backend({ 'GET /api/users': [200, [user]], 'GET /api/admin/senders': [500] });

		await expect(run(fetch)).resolves.toEqual({ users: [user], senders: null, loadFailed: false });
	});

	it('reports a failed load instead of throwing when the user list fails', async () => {
		const { fetch } = backend({
			'GET /api/users': [500],
			'GET /api/admin/senders': [200, { items: [] }]
		});

		await expect(run(fetch)).resolves.toEqual({ users: [], senders: null, loadFailed: true });
	});
});

describe('uzytkownicy create', () => {
	const fields: [string, string][] = [
		['email', 'nowy@example.test'],
		['fullName', 'Nowy Użytkownik'],
		['role', 'admin'],
		['password', 'bardzo-dlugie-haslo-1']
	];

	it('sends the form to the backend and confirms the new account', async () => {
		const api = backend({ 'POST /api/users': [201, { ...user, email: 'nowy@example.test' }] });

		const result = await action('create')(event(fields, api.fetch));

		expect(result).toEqual({ action: 'create', done: 'Utworzono konto nowy@example.test.' });
		expect(api.calls).toEqual([
			{
				method: 'POST',
				url: '/api/users',
				body: {
					email: 'nowy@example.test',
					fullName: 'Nowy Użytkownik',
					role: 'admin',
					password: 'bardzo-dlugie-haslo-1'
				}
			}
		]);
	});

	it('defaults an unknown role to the unprivileged sender role', async () => {
		const api = backend({ 'POST /api/users': [201, user] });
		const tampered = fields.map(([k, v]): [string, string] =>
			k === 'role' ? [k, 'superadmin'] : [k, v]
		);

		await action('create')(event(tampered, api.fetch));

		expect((api.calls[0]?.body as { role: string }).role).toBe('sender');
	});

	it('keeps the typed values, but not the password, when the backend refuses', async () => {
		const api = backend({
			'POST /api/users': [
				409,
				{ code: 'email_taken', message: 'taken', fields: [{ field: 'email', message: 'taken' }] }
			]
		});

		const result = await action('create')(event(fields, api.fetch));

		expect(result).toMatchObject({
			status: 409,
			data: {
				action: 'create',
				values: { email: 'nowy@example.test', fullName: 'Nowy Użytkownik', role: 'admin' },
				fields: { email: 'Ten adres ma już inne konto.' }
			}
		});
		expect(JSON.stringify(result)).not.toContain('bardzo-dlugie-haslo-1');
	});

	it('shows a message per invalid field', async () => {
		const api = backend({
			'POST /api/users': [
				400,
				{
					code: 'invalid_input',
					message: 'x',
					fields: [
						{ field: 'password', message: 'short' },
						{ field: 'role', message: 'bad' }
					]
				}
			]
		});

		const result = await action('create')(event(fields, api.fetch));

		expect(result).toMatchObject({
			status: 400,
			data: { fields: { password: 'Hasło musi mieć od 12 do 128 znaków.', role: 'Wybierz rolę.' } }
		});
	});
});

describe('uzytkownicy update', () => {
	it('sends only the fields the form had', async () => {
		const api = backend({ [`PATCH /api/users/${ID}`]: [200, user] });

		await action('update')(
			event(
				[
					['id', ID],
					['disabled', 'true']
				],
				api.fetch
			)
		);

		expect(api.calls[0]).toEqual({
			method: 'PATCH',
			url: `/api/users/${ID}`,
			body: { disabled: true }
		});
	});

	it('can re-enable an account and change the role at once', async () => {
		const api = backend({ [`PATCH /api/users/${ID}`]: [200, user] });

		await action('update')(
			event(
				[
					['id', ID],
					['disabled', 'false'],
					['role', 'admin']
				],
				api.fetch
			)
		);

		expect(api.calls[0]?.body).toEqual({ role: 'admin', disabled: false });
	});

	it('ignores an unknown role and a disabled value that is not true or false', async () => {
		const api = backend({ [`PATCH /api/users/${ID}`]: [200, user] });

		await action('update')(
			event(
				[
					['id', ID],
					['role', 'root'],
					['disabled', 'maybe']
				],
				api.fetch
			)
		);

		expect(api.calls[0]?.body).toEqual({});
	});

	it('sends a rename, and lets the backend refuse an empty name', async () => {
		const api = backend({ [`PATCH /api/users/${ID}`]: [200, user] });

		await action('update')(
			event(
				[
					['id', ID],
					['fullName', '']
				],
				api.fetch
			)
		);

		expect(api.calls[0]?.body).toEqual({ fullName: '' });
	});

	it('confirms the change with the account e-mail', async () => {
		const api = backend({ [`PATCH /api/users/${ID}`]: [200, user] });

		await expect(
			action('update')(
				event(
					[
						['id', ID],
						['role', 'sender']
					],
					api.fetch
				)
			)
		).resolves.toEqual({
			action: 'update',
			id: ID,
			done: 'Zapisano zmiany konta anna@example.test.'
		});
	});

	it.each([
		['last_admin', 409, /ostatni aktywny administrator/],
		['self_lockout', 409, /własnego konta/],
		['not_found', 404, /już nie ma/]
	])('explains %s in Polish with status %i', async (code, status, text) => {
		const api = backend({ [`PATCH /api/users/${ID}`]: [status, { code, message: 'x' }] });

		const result = await action('update')(
			event(
				[
					['id', ID],
					['disabled', 'true']
				],
				api.fetch
			)
		);

		expect(result).toMatchObject({ status, data: { action: 'update', id: ID } });
		expect((result as { data: { failure: string } }).data.failure).toMatch(text);
	});

	it('names the name field when the backend refuses a rename', async () => {
		const api = backend({
			[`PATCH /api/users/${ID}`]: [
				400,
				{ code: 'invalid_input', message: 'x', fields: [{ field: 'fullName', message: 'empty' }] }
			]
		});

		const result = await action('update')(
			event(
				[
					['id', ID],
					['fullName', ' ']
				],
				api.fetch
			)
		);

		expect(result).toMatchObject({
			status: 400,
			data: { failure: 'Wpisz imię i nazwisko (najwyżej 200 znaków).' }
		});
	});
});

describe('uzytkownicy password', () => {
	it('sets the new password and says the user was signed out everywhere', async () => {
		const api = backend({ [`PUT /api/users/${ID}/password`]: [204] });

		const result = await action('password')(
			event(
				[
					['id', ID],
					['password', 'nowe-bardzo-haslo-1']
				],
				api.fetch
			)
		);

		expect(api.calls[0]).toEqual({
			method: 'PUT',
			url: `/api/users/${ID}/password`,
			body: { password: 'nowe-bardzo-haslo-1' }
		});
		expect(result).toMatchObject({ action: 'password', id: ID });
		expect((result as { done: string }).done).toContain('wylogowany ze wszystkich urządzeń');
	});

	it('shows the password field message for a weak password, and never echoes it', async () => {
		const api = backend({
			[`PUT /api/users/${ID}/password`]: [
				400,
				{ code: 'invalid_input', message: 'x', fields: [{ field: 'password', message: 'short' }] }
			]
		});

		const result = await action('password')(
			event(
				[
					['id', ID],
					['password', 'krotkie']
				],
				api.fetch
			)
		);

		expect(result).toMatchObject({
			status: 400,
			data: { failure: 'Hasło musi mieć od 12 do 128 znaków.' }
		});
		expect(JSON.stringify(result)).not.toContain('krotkie');
	});
});

describe('uzytkownicy sender identity actions', () => {
	const sender = (provider: string) => ({
		id: 's1',
		provider,
		fromEmail: 'anna@example.test',
		status: 'pending'
	});

	it('reports test mode when the provider is the fake one', async () => {
		const api = backend({ [`POST /api/users/${ID}/sender`]: [201, sender('fake')] });

		const result = await action('senderRequest')(event([['id', ID]], api.fetch));

		expect(result).toMatchObject({ action: 'sender', id: ID });
		expect((result as { done: string }).done).toContain('tryb');
		expect((result as { done: string }).done).toContain('żaden e-mail nie został wysłany');
	});

	it('names the address the confirmation link went to', async () => {
		const api = backend({ [`POST /api/users/${ID}/sender`]: [201, sender('sendgrid')] });

		const result = await action('senderRequest')(event([['id', ID]], api.fetch));

		expect(result).toEqual({
			action: 'sender',
			id: ID,
			done: 'SendGrid wysłał link potwierdzający na anna@example.test.'
		});
	});

	it.each([
		['pending', 'czeka na potwierdzenie'],
		['verified', 'potwierdzony'],
		['missing', 'usunięty w SendGrid']
	])('senderCheck labels the status %s', async (status, label) => {
		const api = backend({
			[`GET /api/users/${ID}/sender`]: [200, { ...sender('sendgrid'), status }]
		});

		await expect(action('senderCheck')(event([['id', ID]], api.fetch))).resolves.toEqual({
			action: 'sender',
			id: ID,
			done: `Stan nadawcy: ${label}.`
		});
	});

	it('senderResend and senderRemove call the right endpoints', async () => {
		const api = backend({
			[`POST /api/users/${ID}/sender/resend`]: [204],
			[`DELETE /api/users/${ID}/sender`]: [204]
		});

		await action('senderResend')(event([['id', ID]], api.fetch));
		await action('senderRemove')(event([['id', ID]], api.fetch));

		expect(api.calls.map((c) => `${c.method} ${c.url}`)).toEqual([
			`POST /api/users/${ID}/sender/resend`,
			`DELETE /api/users/${ID}/sender`
		]);
	});

	it.each([
		['sender_rejected', 422, 'SendGrid odrzucił zgłoszenie: already exists'],
		['sender_exists', 409, 'To konto ma już nadawcę — odśwież stronę.'],
		['sender_already_verified', 409, 'Adres jest już potwierdzony.'],
		['sender_not_configured', 404, 'To konto nie ma nadawcy — odśwież stronę.'],
		['provider_error', 502, 'SendGrid nie odpowiedział poprawnie. Spróbuj ponownie za chwilę.']
	])('maps the backend code %s to a Polish message on that row', async (code, status, failure) => {
		const api = backend({
			[`POST /api/users/${ID}/sender`]: [status, { code, message: 'already exists' }]
		});

		const result = await action('senderRequest')(event([['id', ID]], api.fetch));

		expect(result).toMatchObject({ status, data: { action: 'sender', id: ID, failure } });
	});
});
