import { beforeEach, describe, expect, it } from 'vitest';
import { draftOf, hasDrafts, keepDraft, keepDraftsOf } from './drafts.svelte';

describe('reply drafts', () => {
	beforeEach(() => keepDraftsOf('nobody'));

	const write = (user: string, conversation: string, body: string) => {
		const d = draftOf(user, conversation);
		keepDraft(user, conversation, d);
		d.body = body;
		return d;
	};

	it('keeps each conversation and user apart', () => {
		const a = write('u1', 'a', 'Do Jana');
		expect(draftOf('u1', 'a')).toBe(a);
		expect(draftOf('u1', 'b').body).toBe('');
		expect(draftOf('u2', 'a').body).toBe('');
	});

	it('starts a new reply, with a new key, once one was sent', () => {
		const a = write('u1', 'a', 'Do Jana');
		const reopened = draftOf('u1', 'a');
		const { key } = a;
		a.sent();
		expect(reopened.body).toBe('');
		expect(reopened.key).not.toBe(key);
		expect(hasDrafts()).toBe(false);
	});

	it('counts only written text as something to lose', () => {
		write('u1', 'a', ' \n');
		expect(hasDrafts()).toBe(false);
		write('u1', 'b', 'Do Anny');
		expect(hasDrafts()).toBe(true);
	});

	it('drops the drafts of whoever used the tab before', () => {
		write('u1', 'a', 'Do Jana');
		keepDraftsOf('u1');
		expect(hasDrafts()).toBe(true);
		keepDraftsOf('u2');
		expect(hasDrafts()).toBe(false);
	});
});
