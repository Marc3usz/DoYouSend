import { describe, expect, it } from 'vitest';
import { draftOf, hasDrafts, keepDraft } from './drafts';

describe('reply drafts', () => {
	it('keeps each conversation apart, with its key', () => {
		const a = { ...draftOf('a'), body: 'Do Jana' };
		keepDraft('a', a);
		expect(draftOf('b').body).toBe('');
		expect(draftOf('a')).toEqual(a);
		expect(hasDrafts()).toBe(true);
	});

	it('forgets a sent or emptied one', () => {
		keepDraft('a', { body: 'Do Jana', key: 'k' });
		keepDraft('a', { body: '', key: 'k' });
		expect(draftOf('a').body).toBe('');
		expect(draftOf('a').key).not.toBe('k');
		expect(hasDrafts()).toBe(false);
	});
});
