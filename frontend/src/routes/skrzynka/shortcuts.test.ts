import { describe, expect, it } from 'vitest';
import { commandFor } from './shortcuts';

type Modifier = 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey';

const press = (key: string, ...held: Modifier[]) =>
	commandFor({
		key,
		ctrlKey: held.includes('ctrlKey'),
		metaKey: held.includes('metaKey'),
		altKey: held.includes('altKey'),
		shiftKey: held.includes('shiftKey')
	});

describe('commandFor', () => {
	it.each([
		['j', 'down'],
		['k', 'up'],
		['e', 'archive'],
		['r', 'reply'],
		['u', 'back'],
		['c', 'compose'],
		['z', 'undo'],
		['/', 'search'],
		['?', 'help']
	])('%s is %s', (key, want) => {
		expect(press(key)).toBe(want);
	});

	it('tells Shift+U from u', () => {
		expect(press('U', 'shiftKey')).toBe('unread');
	});

	it('works with Caps Lock', () => {
		expect(press('J')).toBe('down');
	});

	it('takes "?" and "/" typed with Shift', () => {
		expect(press('?', 'shiftKey')).toBe('help');
		expect(press('/', 'shiftKey')).toBe('search');
	});

	it('leaves browser commands alone', () => {
		expect(press('r', 'ctrlKey')).toBeNull();
		expect(press('c', 'metaKey')).toBeNull();
		expect(press('e', 'altKey')).toBeNull();
		expect(press('E', 'shiftKey')).toBeNull();
	});

	it('ignores other keys', () => {
		expect(press('x')).toBeNull();
		expect(press('Enter')).toBeNull();
	});
});
