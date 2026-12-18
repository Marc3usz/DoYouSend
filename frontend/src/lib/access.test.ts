import { describe, expect, it } from 'vitest';
import type { User } from './api/auth';
import { canOpen, loginHref, navLinks, nextPath } from './access';

const user = (role: User['role']): User => ({
	id: '00000000-0000-4000-8000-000000000001',
	email: 'osoba@example.test',
	fullName: 'Anna Testowa',
	role,
	disabled: false,
	createdAt: '2026-10-01T08:00:00Z',
	lastLoginAt: null
});

describe('canOpen', () => {
	it.each([
		['/login', null, 'ok'],
		['/', null, 'login'],
		['/wiadomosci', null, 'login'],
		['/wiadomosci', 'sender', 'ok'],
		['/historia', null, 'login'],
		['/historia/1', 'sender', 'ok'],
		['/odbiorcy', 'sender', 'forbidden'],
		['/odbiorcy/import', 'sender', 'forbidden'],
		['/grupy/1', 'sender', 'forbidden'],
		['/admin', 'sender', 'forbidden'],
		['/admin/uzytkownicy', 'admin', 'ok'],
		['/administracja-cos', 'sender', 'ok']
	] as const)('%s for %s is %s', (path, role, want) => {
		expect(canOpen(role ? user(role) : null, path)).toBe(want);
	});
});

describe('nextPath', () => {
	it.each([
		[null, '/'],
		['/odbiorcy?q=jan', '/odbiorcy?q=jan'],
		['https://zla-strona.example', '/'],
		['//zla-strona.example', '/'],
		['/\\zla-strona.example', '/'],
		['/login', '/'],
		['odbiorcy', '/']
	])('%s -> %s', (raw, want) => {
		expect(nextPath(raw)).toBe(want);
	});
});

describe('navLinks', () => {
	it('shows a sender the composer, the inbox and the history', () => {
		expect(navLinks(user('sender')).map((l) => l.href)).toEqual([
			'/wiadomosci',
			'/skrzynka',
			'/historia'
		]);
	});
	it('lets a sender open the inbox and a thread', () => {
		expect(canOpen(user('sender'), '/skrzynka')).toBe('ok');
		expect(canOpen(user('sender'), '/skrzynka/1')).toBe('ok');
		expect(canOpen(null, '/skrzynka')).toBe('login');
	});
	it('shows an admin the panel and the sender addresses', () => {
		const hrefs = navLinks(user('admin')).map((l) => l.href);
		expect(hrefs).toContain('/admin');
		expect(hrefs).toContain('/admin/nadawcy');
	});
	it('lets every signed-in user open their account page', () => {
		expect(canOpen(user('sender'), '/konto')).toBe('ok');
		expect(canOpen(null, '/konto')).toBe('login');
	});
	it('keeps the sender addresses page for admins', () => {
		expect(canOpen(user('sender'), '/admin/nadawcy')).toBe('forbidden');
	});
	it('is empty before logging in', () => {
		expect(navLinks(null)).toEqual([]);
	});
});

describe('loginHref', () => {
	it.each([
		['/wiadomosci', '', '/login?next=%2Fwiadomosci'],
		['/wiadomosci', '?kopia=b1', '/login?next=%2Fwiadomosci%3Fkopia%3Db1'],
		['/', '', '/login'],
		['/login', '?next=/x', '/login']
	])('%s%s -> %s', (path, search, want) => {
		expect(loginHref(path, search)).toBe(want);
		// The login page must accept what we send it.
		const next = new URL(want, 'http://x').searchParams.get('next');
		if (next) expect(nextPath(next)).toBe(path + search);
	});
});
