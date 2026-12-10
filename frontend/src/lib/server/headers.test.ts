import { describe, expect, it } from 'vitest';
import { apiOrigin, forwardedHeaders, relayedHeaders } from './backend';

describe('forwardedHeaders', () => {
	it.each([
		'host',
		'connection',
		'keep-alive',
		'transfer-encoding',
		'upgrade',
		'content-length',
		'accept-encoding',
		'expect'
	])('drops %s', (name) => {
		const out = forwardedHeaders(new Headers({ [name]: 'x', accept: 'application/json' }));

		expect(out.has(name)).toBe(false);
		expect(out.get('accept')).toBe('application/json');
	});

	it('matches header names case-insensitively', () => {
		const out = forwardedHeaders(
			new Headers([
				['HOST', 'localhost'],
				['Cookie', 'dys_session=t']
			])
		);

		expect(out.has('host')).toBe(false);
		expect(out.get('cookie')).toBe('dys_session=t');
	});
});

describe('relayedHeaders', () => {
	it.each(['connection', 'keep-alive', 'transfer-encoding', 'content-encoding', 'content-length'])(
		'drops %s',
		(name) => {
			const out = relayedHeaders(new Headers({ [name]: 'x', 'content-type': 'application/json' }));

			expect(out.has(name)).toBe(false);
			expect(out.get('content-type')).toBe('application/json');
		}
	);

	it('keeps several Set-Cookie headers apart instead of folding them into one line', () => {
		const source = new Headers();
		source.append('set-cookie', 'a=1; Path=/; Expires=Fri, 09 Oct 2026 22:00:00 GMT');
		source.append('set-cookie', 'b=2; Path=/');

		expect(relayedHeaders(source).getSetCookie()).toEqual([
			'a=1; Path=/; Expires=Fri, 09 Oct 2026 22:00:00 GMT',
			'b=2; Path=/'
		]);
	});

	it('adds no Set-Cookie when the backend sent none', () => {
		expect(relayedHeaders(new Headers({ 'x-a': '1' })).getSetCookie()).toEqual([]);
	});
});

describe('apiOrigin', () => {
	it('has no trailing slash', () => {
		expect(apiOrigin()).not.toMatch(/\/$/);
		expect(apiOrigin()).toMatch(/^https?:\/\//);
	});
});
