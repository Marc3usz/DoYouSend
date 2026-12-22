import { describe, expect, it, vi } from 'vitest';
import { onInboxRefresh, refreshInbox } from './refresh';

describe('refreshInbox', () => {
	it('runs everything registered, also when one part fails', async () => {
		const list = vi.fn(() => Promise.reject(new Error('offline')));
		const badge = vi.fn(() => Promise.resolve());
		const off = [onInboxRefresh(list), onInboxRefresh(badge)];
		await expect(refreshInbox()).resolves.toBeUndefined();
		expect(list).toHaveBeenCalledOnce();
		expect(badge).toHaveBeenCalledOnce();

		off.forEach((stop) => stop());
		await refreshInbox();
		expect(badge).toHaveBeenCalledOnce();
	});
});
