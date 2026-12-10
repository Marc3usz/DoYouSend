import { beforeEach, describe, expect, it, vi } from 'vitest';
import { apiOrigin, forwardedHeaders, relayedHeaders } from './backend';

// A mutable stand-in for $env/dynamic/public, so apiOrigin() reads what each test sets.
const mocked = vi.hoisted(() => ({ env: {} as Record<string, string | undefined> }));
vi.mock('$env/dynamic/public', () => mocked);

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
	beforeEach(() => {
		mocked.env = {};
	});

	it('falls back to the local backend when PUBLIC_API_URL is not set', () => {
		expect(apiOrigin()).toBe('http://localhost:8080');
	});

	it('falls back too when PUBLIC_API_URL is empty', () => {
		mocked.env.PUBLIC_API_URL = '';

		expect(apiOrigin()).toBe('http://localhost:8080');
	});

	it.each([
		['http://api.example.test', 'http://api.example.test'],
		['http://api.example.test/', 'http://api.example.test'],
		['http://api.example.test///', 'http://api.example.test'],
		['https://api.example.test:8443/base/', 'https://api.example.test:8443/base']
	])('turns %s into %s: callers append a path that starts with a slash', (configured, expected) => {
		mocked.env.PUBLIC_API_URL = configured;

		expect(apiOrigin()).toBe(expected);
	});
});
