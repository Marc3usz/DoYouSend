// Contract tests of the thin API wrappers: each one must call the endpoint written down
// here (kept in line with docs/api/openapi.yaml by hand; this file does not read it) with
// the right method, path, query and body. A typo would only show up as a 404 in the browser.
import { describe, expect, it } from 'vitest';
import {
	createUser,
	emailProfile,
	listAudit,
	listSenders,
	getSettings,
	removeSender,
	requestSender,
	resendSenderVerification,
	resetPassword,
	sendTestMessage,
	sendingConfig,
	senderStatus,
	updateSettings,
	updateUser
} from './admin';
import {
	addGroupMembers,
	createGroup,
	type GroupInput,
	type RecipientSelection,
	deleteGroup,
	getGroup,
	listGroupMembers,
	listGroups,
	removeGroupMembers,
	resolveSelection,
	updateGroup
} from './groups';
import { previewMessage } from './messages';
import {
	checkImportFile,
	checkNotionImport,
	createRecipient,
	deleteRecipient,
	fixRecipientContact,
	getRecipient,
	getRecipientCounts,
	importFile,
	importFromNotion,
	listAllRecipients,
	listDuplicates,
	listRecipients,
	lookupRecipients,
	updateRecipient,
	type RecipientInput
} from './recipients';
import {
	addSenderAddress,
	addSenderDomain,
	listSenderAddresses,
	listSenderDomains,
	mySenders,
	removeSenderAddress,
	removeSenderDomain,
	updateSenderAddress,
	validateSenderDomain
} from './senders';

type Recorded = { url: string; method: string; body: unknown; headers: Headers };

/** A fetch that records the call and answers 200 with `answer` (or 204 for undefined). */
function recorder(answer?: unknown): { fetch: typeof fetch; calls: Recorded[] } {
	const calls: Recorded[] = [];
	const fake: typeof fetch = async (input, init) => {
		const body = init?.body;
		calls.push({
			url: String(input),
			method: init?.method ?? 'GET',
			body: typeof body === 'string' ? JSON.parse(body) : body,
			headers: new Headers(init?.headers)
		});
		return answer === undefined
			? new Response(null, { status: 204 })
			: new Response(JSON.stringify(answer), { status: 200 });
	};
	return { fetch: fake, calls };
}

/** The one recorded call; fails the test when there was none. */
function only(calls: Recorded[]): Recorded {
	const call = calls[0];
	if (!call) throw new Error('no request was sent');
	return call;
}

// Complete payloads: a new required field in GroupInput or RecipientInput must break
// compilation here, not slip through a cast.
const groupInput: GroupInput = { name: 'Rada rodziców', description: 'Rodzice klasy 3A' };
const recipientInput: RecipientInput = {
	firstName: 'Anna',
	lastName: 'Testowa',
	email: 'anna@example.test',
	phone: '+48500100101',
	type: 'parent',
	classes: ['3A']
};
const selection: RecipientSelection = {
	groupIds: ['00000000-0000-4000-8000-0000000000a1'],
	recipientIds: [],
	excludedRecipientIds: []
};

const ID = '00000000-0000-4000-8000-000000000001';
const TRICKY = 'a/b c?d#e'; // must be escaped into one path segment
const ESCAPED = encodeURIComponent(TRICKY);

type Case = {
	name: string;
	call: (f: typeof fetch) => Promise<unknown>;
	method: string;
	url: string;
	body?: unknown;
};

const cases: Case[] = [
	// admin: users
	{
		name: 'createUser',
		call: (f) =>
			createUser({ email: 'a@example.test', fullName: 'A', role: 'sender', password: 'p' }, f),
		method: 'POST',
		url: '/api/users',
		body: { email: 'a@example.test', fullName: 'A', role: 'sender', password: 'p' }
	},
	{
		name: 'updateUser',
		call: (f) => updateUser(TRICKY, { disabled: true }, f),
		method: 'PATCH',
		url: `/api/users/${ESCAPED}`,
		body: { disabled: true }
	},
	{
		name: 'resetPassword',
		call: (f) => resetPassword(ID, 'nowe-haslo-12345', f),
		method: 'PUT',
		url: `/api/users/${ID}/password`,
		body: { password: 'nowe-haslo-12345' }
	},
	// admin: sender identities, config, settings
	{ name: 'listSenders', call: (f) => listSenders(f), method: 'GET', url: '/api/admin/senders' },
	{
		name: 'requestSender',
		call: (f) => requestSender(TRICKY, f),
		method: 'POST',
		url: `/api/users/${ESCAPED}/sender`
	},
	{
		name: 'senderStatus',
		call: (f) => senderStatus(TRICKY, f),
		method: 'GET',
		url: `/api/users/${ESCAPED}/sender`
	},
	{
		name: 'resendSenderVerification',
		call: (f) => resendSenderVerification(ID, f),
		method: 'POST',
		url: `/api/users/${ID}/sender/resend`
	},
	{
		name: 'removeSender',
		call: (f) => removeSender(ID, f),
		method: 'DELETE',
		url: `/api/users/${ID}/sender`
	},
	{ name: 'sendingConfig', call: (f) => sendingConfig(f), method: 'GET', url: '/api/admin/config' },
	{ name: 'getSettings', call: (f) => getSettings(f), method: 'GET', url: '/api/admin/settings' },
	{
		name: 'updateSettings',
		call: (f) => updateSettings({ sms_max_parts: '3', email_from: null }, true, f),
		method: 'PATCH',
		url: '/api/admin/settings',
		body: { values: { sms_max_parts: '3', email_from: null }, confirmLiveSending: true }
	},
	{
		name: 'sendTestMessage',
		call: (f) => sendTestMessage({ channel: 'sms', to: '+48500100101' }, f),
		method: 'POST',
		url: '/api/admin/settings/test',
		body: { channel: 'sms', to: '+48500100101' }
	},
	{
		name: 'emailProfile',
		call: (f) => emailProfile(f),
		method: 'GET',
		url: '/api/admin/providers/email/profile'
	},
	// groups
	{ name: 'listGroups', call: (f) => listGroups(f), method: 'GET', url: '/api/groups' },
	{
		name: 'getGroup',
		call: (f) => getGroup(TRICKY, f),
		method: 'GET',
		url: `/api/groups/${ESCAPED}`
	},
	{
		name: 'createGroup',
		call: (f) => createGroup(groupInput, f),
		method: 'POST',
		url: '/api/groups',
		body: groupInput
	},
	{
		name: 'updateGroup',
		call: (f) => updateGroup(ID, { ...groupInput, name: 'Nowa' }, f),
		method: 'PUT',
		url: `/api/groups/${ID}`,
		body: { ...groupInput, name: 'Nowa' }
	},
	{
		name: 'deleteGroup',
		call: (f) => deleteGroup(ID, f),
		method: 'DELETE',
		url: `/api/groups/${ID}`
	},
	{
		name: 'listGroupMembers',
		call: (f) => listGroupMembers(ID, f),
		method: 'GET',
		url: `/api/groups/${ID}/members`
	},
	{
		name: 'addGroupMembers',
		call: (f) => addGroupMembers(ID, ['r1', 'r2'], f),
		method: 'POST',
		url: `/api/groups/${ID}/members`,
		body: { recipientIds: ['r1', 'r2'] }
	},
	{
		name: 'removeGroupMembers',
		call: (f) => removeGroupMembers(ID, ['r1'], f),
		method: 'POST',
		url: `/api/groups/${ID}/members/remove`,
		body: { recipientIds: ['r1'] }
	},
	{
		name: 'resolveSelection',
		call: (f) => resolveSelection(selection, f),
		method: 'POST',
		url: '/api/groups/resolve',
		body: selection
	},
	// messages
	{
		name: 'previewMessage',
		call: (f) =>
			previewMessage({ subject: 'Temat', body: ' Treść {{imie}} ', channels: ['sms'] }, f),
		method: 'POST',
		url: '/api/messages/preview',
		body: { subject: 'Temat', body: ' Treść {{imie}} ', channels: ['sms'] }
	},
	// recipients
	{
		name: 'checkNotionImport',
		call: (f) => checkNotionImport(f),
		method: 'POST',
		url: '/api/recipients/import/notion/check'
	},
	{
		name: 'importFromNotion',
		call: (f) => importFromNotion(f),
		method: 'POST',
		url: '/api/recipients/import/notion'
	},
	{
		name: 'listDuplicates',
		call: (f) => listDuplicates(f),
		method: 'GET',
		url: '/api/recipients/duplicates'
	},
	{
		name: 'fixRecipientContact',
		call: (f) => fixRecipientContact(TRICKY, { email: 'a@example.test' }, f),
		method: 'PATCH',
		url: `/api/recipients/${ESCAPED}/contact`,
		body: { email: 'a@example.test' }
	},
	{
		name: 'getRecipient',
		call: (f) => getRecipient(TRICKY, f),
		method: 'GET',
		url: `/api/recipients/${ESCAPED}`
	},
	{
		name: 'createRecipient',
		call: (f) => createRecipient(recipientInput, f),
		method: 'POST',
		url: '/api/recipients',
		body: recipientInput
	},
	{
		name: 'updateRecipient',
		call: (f) => updateRecipient(ID, { ...recipientInput, firstName: 'Celina' }, f),
		method: 'PUT',
		url: `/api/recipients/${ID}`,
		body: { ...recipientInput, firstName: 'Celina' }
	},
	{
		name: 'deleteRecipient',
		call: (f) => deleteRecipient(ID, f),
		method: 'DELETE',
		url: `/api/recipients/${ID}`
	},
	// sender addresses and domains
	{ name: 'mySenders', call: (f) => mySenders(f), method: 'GET', url: '/api/me/senders' },
	{
		name: 'listSenderDomains',
		call: (f) => listSenderDomains(f),
		method: 'GET',
		url: '/api/admin/sender-domains'
	},
	{
		name: 'addSenderDomain',
		call: (f) => addSenderDomain('szkola.example.test', f),
		method: 'POST',
		url: '/api/admin/sender-domains',
		body: { domain: 'szkola.example.test' }
	},
	{
		name: 'validateSenderDomain',
		call: (f) => validateSenderDomain(TRICKY, f),
		method: 'POST',
		url: `/api/admin/sender-domains/${ESCAPED}/validate`
	},
	{
		name: 'removeSenderDomain',
		call: (f) => removeSenderDomain(TRICKY, f),
		method: 'DELETE',
		url: `/api/admin/sender-domains/${ESCAPED}`
	},
	{
		name: 'listSenderAddresses',
		call: (f) => listSenderAddresses(f),
		method: 'GET',
		url: '/api/admin/sender-addresses'
	},
	{
		name: 'addSenderAddress',
		call: (f) => addSenderAddress({ email: 'a@example.test', name: 'A', userIds: [ID] }, f),
		method: 'POST',
		url: '/api/admin/sender-addresses',
		body: { email: 'a@example.test', name: 'A', userIds: [ID] }
	},
	{
		name: 'updateSenderAddress',
		call: (f) => updateSenderAddress(TRICKY, { name: 'B' }, f),
		method: 'PATCH',
		url: `/api/admin/sender-addresses/${ESCAPED}`,
		body: { name: 'B' }
	},
	{
		name: 'removeSenderAddress',
		call: (f) => removeSenderAddress(TRICKY, f),
		method: 'DELETE',
		url: `/api/admin/sender-addresses/${ESCAPED}`
	}
];

describe('API wrappers hit the documented endpoint', () => {
	it.each(cases)('$name: $method $url', async ({ call, method, url, body }) => {
		const { fetch, calls } = recorder(method === 'DELETE' ? undefined : {});

		await call(fetch);

		expect(calls).toHaveLength(1);
		expect(only(calls).method).toBe(method);
		expect(only(calls).url).toBe(url);
		if (body === undefined) expect(only(calls).body).toBeUndefined();
		else expect(only(calls).body).toEqual(body);
	});

	it('sends JSON bodies as application/json and bodiless calls without a content type', async () => {
		const withBody = recorder({});
		await createGroup(groupInput, withBody.fetch);
		const withoutBody = recorder({});
		await listGroups(withoutBody.fetch);

		expect(only(withBody.calls).headers.get('content-type')).toBe('application/json');
		expect(only(withoutBody.calls).headers.has('content-type')).toBe(false);
	});

	it('keeps the message body byte for byte (never trimmed or reformatted)', async () => {
		const { fetch, calls } = recorder({});
		const body = '  Linia 1\r\n\tLinia 2  \n';

		await previewMessage({ subject: 's', body }, fetch);

		expect((only(calls).body as { body: string }).body).toBe(body);
	});
});

describe('file imports', () => {
	it.each([
		['checkImportFile', checkImportFile, '/api/recipients/import/check'],
		['importFile', importFile, '/api/recipients/import']
	])('%s uploads the file as multipart form data', async (_name, call, url) => {
		const { fetch, calls } = recorder({ valid: 0 });
		const file = new File(['imie,nazwisko\nAnna,Testowa\n'], 'odbiorcy.csv', { type: 'text/csv' });

		await call(file, fetch);

		expect(only(calls).method).toBe('POST');
		expect(only(calls).url).toBe(url);
		expect(only(calls).body).toBeInstanceOf(FormData);
		expect((only(calls).body as FormData).get('file')).toBeInstanceOf(File);
		// The browser adds the multipart boundary; a hand-set type would break it.
		expect(only(calls).headers.has('content-type')).toBe(false);
	});
});

describe('listAudit', () => {
	it('always sends the page and leaves out empty filters', async () => {
		const { fetch, calls } = recorder({ items: [], total: 0 });

		await listAudit(
			{ limit: 50, offset: 100, action: '', userId: undefined, from: '2026-10-01' },
			fetch
		);

		const url = new URL(only(calls).url, 'http://x');
		expect(url.pathname).toBe('/api/audit');
		expect(Object.fromEntries(url.searchParams)).toEqual({
			limit: '50',
			offset: '100',
			from: '2026-10-01'
		});
	});

	it('passes every filter that is set', async () => {
		const { fetch, calls } = recorder({ items: [], total: 0 });

		await listAudit(
			{ limit: 10, offset: 0, action: 'login', userId: ID, from: '2026-10-01', to: '2026-10-31' },
			fetch
		);

		expect(Object.fromEntries(new URL(only(calls).url, 'http://x').searchParams)).toEqual({
			limit: '10',
			offset: '0',
			action: 'login',
			userId: ID,
			from: '2026-10-01',
			to: '2026-10-31'
		});
	});
});

describe('listRecipients', () => {
	it('sends no query string without filters', async () => {
		const { fetch, calls } = recorder({ items: [], total: 0 });

		await listRecipients({}, fetch);

		expect(only(calls).url).toBe('/api/recipients');
	});

	it('drops empty and undefined filters and encodes the rest', async () => {
		const { fetch, calls } = recorder({ items: [], total: 0 });

		await listRecipients({ q: 'Zażółć gęślą', type: undefined, limit: 20, offset: 0 }, fetch);

		const url = new URL(only(calls).url, 'http://x');
		expect(Object.fromEntries(url.searchParams)).toEqual({
			q: 'Zażółć gęślą',
			limit: '20',
			offset: '0'
		});
	});
});

describe('listAllRecipients', () => {
	function pagedBackend(total: number) {
		const offsets: number[] = [];
		const fake: typeof fetch = async (input) => {
			const url = new URL(String(input), 'http://x');
			const offset = Number(url.searchParams.get('offset'));
			const limit = Number(url.searchParams.get('limit'));
			offsets.push(offset);
			const items = Array.from(
				{ length: Math.max(0, Math.min(limit, total - offset)) },
				(_, i) => ({ id: `r${offset + i}` })
			);
			return new Response(JSON.stringify({ items, total }), { status: 200 });
		};
		return { fake, offsets };
	}

	it('reads 200 at a time until it has everything', async () => {
		const { fake, offsets } = pagedBackend(450);

		const all = await listAllRecipients({}, fake);

		expect(all).toHaveLength(450);
		expect(offsets).toEqual([0, 200, 400]);
		expect(new Set(all.map((r) => r.id)).size).toBe(450);
	});

	it('stops after one call when everything fits on the first page', async () => {
		const { fake, offsets } = pagedBackend(5);

		expect(await listAllRecipients({}, fake)).toHaveLength(5);
		expect(offsets).toEqual([0]);
	});

	it('stops on an empty page instead of looping when the total is overstated', async () => {
		const offsets: number[] = [];
		const fake: typeof fetch = async (input) => {
			offsets.push(Number(new URL(String(input), 'http://x').searchParams.get('offset')));
			return new Response(JSON.stringify({ items: [], total: 999 }), { status: 200 });
		};

		expect(await listAllRecipients({}, fake)).toEqual([]);
		expect(offsets).toEqual([0]);
	});

	it('carries the filter into every page request', async () => {
		const urls: string[] = [];
		const fake: typeof fetch = async (input) => {
			urls.push(String(input));
			return new Response(JSON.stringify({ items: [], total: 0 }), { status: 200 });
		};

		await listAllRecipients({ issue: 'email' }, fake);

		expect(new URL(urls[0] ?? '', 'http://x').searchParams.get('issue')).toBe('email');
	});
});

describe('getRecipientCounts', () => {
	it('renames the without* fields of the API to no*', async () => {
		const { fetch, calls } = recorder({
			total: 10,
			parents: 6,
			students: 4,
			withoutEmail: 3,
			withoutPhone: 2,
			unreachable: 1
		});

		const counts = await getRecipientCounts(fetch);

		expect(only(calls).url).toBe('/api/recipients/stats');
		expect(counts).toEqual({
			total: 10,
			parents: 6,
			students: 4,
			noEmail: 3,
			noPhone: 2,
			unreachable: 1
		});
	});
});

describe('lookupRecipients', () => {
	it('joins an id list into one comma separated parameter', async () => {
		const { fetch, calls } = recorder({ items: [], total: 0 });

		await lookupRecipients({ ids: ['a', 'b', 'c'], limit: 3 }, fetch);

		const params = new URL(only(calls).url, 'http://x').searchParams;
		expect(params.get('ids')).toBe('a,b,c');
		expect(params.get('limit')).toBe('3');
	});

	it('omits an empty id list', async () => {
		const { fetch, calls } = recorder({ items: [], total: 0 });

		await lookupRecipients({ ids: [] }, fetch);

		expect(only(calls).url).toBe('/api/recipients/lookup');
	});
});

describe('error handling', () => {
	it('turns a non-2xx answer into an ApiError that keeps the parsed body', async () => {
		const fake: typeof fetch = async () =>
			new Response(JSON.stringify({ code: 'not_found', message: 'not found' }), { status: 404 });

		await expect(getGroup(ID, fake)).rejects.toMatchObject({
			name: 'ApiError',
			status: 404,
			message: `GET /groups/${ID} -> 404`,
			body: { code: 'not_found' }
		});
	});

	it('survives an error answer that is not JSON', async () => {
		const fake: typeof fetch = async () =>
			new Response('<html>bad gateway</html>', { status: 502 });

		await expect(listGroups(fake)).rejects.toMatchObject({ status: 502, body: undefined });
	});
});
